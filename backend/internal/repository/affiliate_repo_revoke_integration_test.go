//go:build integration

package repository

import (
	"context"
	"fmt"
	"testing"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/payment"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

// insertReturningID 执行一条 RETURNING id 的写入并返回生成的 ID。
func insertReturningID(t *testing.T, ctx context.Context, client *dbent.Client, query string, args ...any) int64 {
	t.Helper()
	rows, err := client.QueryContext(ctx, query, args...)
	require.NoError(t, err)
	defer func() { _ = rows.Close() }()
	require.True(t, rows.Next())
	var id int64
	require.NoError(t, rows.Scan(&id))
	return id
}

// insertAffiliateAccrueLedger 直接写一条 accrue 流水，不改动 user_affiliates 上的额度，
// 用来构造「额度已被转走」等 AccrueQuota 造不出来的状态，返回流水 ID。
func insertAffiliateAccrueLedger(t *testing.T, ctx context.Context, client *dbent.Client, inviterID, inviteeID int64, amount float64, frozenUntil string, sourceOrderID *int64) int64 {
	t.Helper()
	return insertReturningID(t, ctx, client, `
INSERT INTO user_affiliate_ledger (user_id, action, amount, source_user_id, source_order_id, frozen_until, created_at, updated_at)
VALUES ($1, 'accrue', $2, $3, $4, `+frozenUntil+`, NOW(), NOW())
RETURNING id`, inviterID, amount, inviteeID, sourceOrderID)
}

func queryAffiliateRevokedState(t *testing.T, ctx context.Context, client *dbent.Client, ledgerID int64) (bool, int64, string, bool) {
	t.Helper()
	rows, err := client.QueryContext(ctx, `
SELECT revoked_at IS NOT NULL,
       COALESCE(revoked_by, 0),
       COALESCE(revoke_reason, ''),
       frozen_until IS NOT NULL
FROM user_affiliate_ledger
WHERE id = $1`, ledgerID)
	require.NoError(t, err)
	defer func() { _ = rows.Close() }()
	require.True(t, rows.Next())
	var revoked bool
	var revokedBy int64
	var reason string
	var frozen bool
	require.NoError(t, rows.Scan(&revoked, &revokedBy, &reason, &frozen))
	return revoked, revokedBy, reason, frozen
}

// TestAffiliateRepository_RevokeAccrue_DeductsAvailableQuotaAndExcludesFromSums 覆盖已解冻
// 返利的取消主路径：从可用额度扣回、历史返利等额下调、流水记下操作人与原因，且不再
// 计入从该被邀请人累计获得的返利；重复取消被拒绝且不再次扣减。
func TestAffiliateRepository_RevokeAccrue_DeductsAvailableQuotaAndExcludesFromSums(t *testing.T) {
	ctx := context.Background()
	tx := testEntTx(t)
	txCtx := dbent.NewTxContext(ctx, tx)
	client := tx.Client()
	repo := NewAffiliateRepository(client, integrationDB)

	inviter := mustCreateAffiliateWithdrawUser(t, client, "revoke-inviter")
	invitee := mustCreateAffiliateWithdrawUser(t, client, "revoke-invitee")
	mustSeedAffiliateQuota(t, txCtx, client, inviter.ID, 20, 0, 30)

	applied, err := repo.AccrueQuota(txCtx, inviter.ID, invitee.ID, 2, 0, nil)
	require.NoError(t, err)
	require.True(t, applied)
	ledgerID := int64(querySingleInt(t, txCtx, client,
		"SELECT MAX(id)::integer FROM user_affiliate_ledger WHERE user_id = $1 AND action = 'accrue'", inviter.ID))
	require.Positive(t, ledgerID)

	result, err := repo.RevokeAccrue(txCtx, ledgerID, 7, "  开票订单不返利  ")
	require.NoError(t, err)
	require.Equal(t, ledgerID, result.LedgerID)
	require.Equal(t, inviter.ID, result.UserID)
	require.InDelta(t, 2.0, result.Amount, 1e-9)
	require.InDelta(t, 2.0, result.DeductedAmount, 1e-9)
	require.InDelta(t, 0.0, result.UnrecoveredAmount, 1e-9)
	require.InDelta(t, 20.0, result.AvailableQuotaAfter, 1e-9)
	require.InDelta(t, 0.0, result.FrozenQuotaAfter, 1e-9)
	require.InDelta(t, 30.0, result.HistoryQuotaAfter, 1e-9)
	require.False(t, result.RevokedAt.IsZero())

	require.InDelta(t, 20.0, querySingleFloat(t, txCtx, client,
		"SELECT aff_quota::double precision FROM user_affiliates WHERE user_id = $1", inviter.ID), 1e-9)
	require.InDelta(t, 30.0, querySingleFloat(t, txCtx, client,
		"SELECT aff_history_quota::double precision FROM user_affiliates WHERE user_id = $1", inviter.ID), 1e-9)

	revoked, revokedBy, reason, frozen := queryAffiliateRevokedState(t, txCtx, client, ledgerID)
	require.True(t, revoked)
	require.Equal(t, int64(7), revokedBy)
	require.Equal(t, "开票订单不返利", reason)
	require.False(t, frozen)

	accrued, err := repo.GetAccruedRebateFromInvitee(txCtx, inviter.ID, invitee.ID)
	require.NoError(t, err)
	require.InDelta(t, 0.0, accrued, 1e-9)

	_, err = repo.RevokeAccrue(txCtx, ledgerID, 7, "")
	require.ErrorIs(t, err, service.ErrAffiliateRebateAlreadyRevoked)
	require.InDelta(t, 20.0, querySingleFloat(t, txCtx, client,
		"SELECT aff_quota::double precision FROM user_affiliates WHERE user_id = $1", inviter.ID), 1e-9)
}

// TestAffiliateRepository_RevokeAccrue_DeductsFrozenQuotaAndClearsFreeze 验证冻结中的返利
// （含已过冻结期但尚未解冻的）从冻结额度扣回，并清掉 frozen_until，之后的解冻不会再
// 把这笔额度转入可用额度。
func TestAffiliateRepository_RevokeAccrue_DeductsFrozenQuotaAndClearsFreeze(t *testing.T) {
	for _, tc := range []struct {
		name        string
		frozenUntil string
	}{
		{name: "still frozen", frozenUntil: "NOW() + INTERVAL '1 hour'"},
		{name: "matured but not thawed", frozenUntil: "NOW() - INTERVAL '1 hour'"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			tx := testEntTx(t)
			txCtx := dbent.NewTxContext(ctx, tx)
			client := tx.Client()
			repo := NewAffiliateRepository(client, integrationDB)

			inviter := mustCreateAffiliateWithdrawUser(t, client, "revoke-frozen")
			invitee := mustCreateAffiliateWithdrawUser(t, client, "revoke-frozen-invitee")
			mustSeedAffiliateQuota(t, txCtx, client, inviter.ID, 3, 10, 13)
			ledgerID := insertAffiliateAccrueLedger(t, txCtx, client, inviter.ID, invitee.ID, 10, tc.frozenUntil, nil)

			result, err := repo.RevokeAccrue(txCtx, ledgerID, 7, "")
			require.NoError(t, err)
			require.InDelta(t, 10.0, result.DeductedAmount, 1e-9)
			require.InDelta(t, 0.0, result.UnrecoveredAmount, 1e-9)
			require.InDelta(t, 3.0, result.AvailableQuotaAfter, 1e-9)
			require.InDelta(t, 0.0, result.FrozenQuotaAfter, 1e-9)
			require.InDelta(t, 3.0, result.HistoryQuotaAfter, 1e-9)

			revoked, _, _, frozen := queryAffiliateRevokedState(t, txCtx, client, ledgerID)
			require.True(t, revoked)
			require.False(t, frozen, "revoked rebate must no longer be thawable")

			thawed, err := repo.ThawFrozenQuota(txCtx, inviter.ID)
			require.NoError(t, err)
			require.InDelta(t, 0.0, thawed, 1e-9)
			require.InDelta(t, 3.0, querySingleFloat(t, txCtx, client,
				"SELECT aff_quota::double precision FROM user_affiliates WHERE user_id = $1", inviter.ID), 1e-9)
		})
	}
}

// TestAffiliateRepository_RevokeAccrue_ReportsUnrecoveredWhenQuotaAlreadyPaidOut 验证返利
// 已被转余额或提现、可用额度不足以覆盖时：额度扣到 0、取消照样成立，差额作为未扣回
// 金额返回，不动用户余额。
func TestAffiliateRepository_RevokeAccrue_ReportsUnrecoveredWhenQuotaAlreadyPaidOut(t *testing.T) {
	ctx := context.Background()
	tx := testEntTx(t)
	txCtx := dbent.NewTxContext(ctx, tx)
	client := tx.Client()
	repo := NewAffiliateRepository(client, integrationDB)

	inviter := mustCreateAffiliateWithdrawUser(t, client, "revoke-paid-out")
	invitee := mustCreateAffiliateWithdrawUser(t, client, "revoke-paid-out-invitee")
	mustSeedAffiliateQuota(t, txCtx, client, inviter.ID, 8, 0, 30)
	ledgerID := insertAffiliateAccrueLedger(t, txCtx, client, inviter.ID, invitee.ID, 20, "NULL", nil)

	records, total, err := repo.ListAffiliateRebateRecords(txCtx, service.AffiliateRecordFilter{
		Search:   invitee.Email,
		Page:     1,
		PageSize: 20,
		SortDesc: true,
	})
	require.NoError(t, err)
	require.EqualValues(t, 1, total)
	require.Len(t, records, 1)
	require.Equal(t, ledgerID, records[0].LedgerID)
	require.Nil(t, records[0].RevokedAt)
	require.False(t, records[0].Frozen)
	require.NotNil(t, records[0].RevocableAmount)
	require.InDelta(t, 8.0, *records[0].RevocableAmount, 1e-9)

	result, err := repo.RevokeAccrue(txCtx, ledgerID, 7, "开票订单")
	require.NoError(t, err)
	require.InDelta(t, 20.0, result.Amount, 1e-9)
	require.InDelta(t, 8.0, result.DeductedAmount, 1e-9)
	require.InDelta(t, 12.0, result.UnrecoveredAmount, 1e-9)
	require.InDelta(t, 0.0, result.AvailableQuotaAfter, 1e-9)
	require.InDelta(t, 22.0, result.HistoryQuotaAfter, 1e-9)

	require.InDelta(t, 0.0, querySingleFloat(t, txCtx, client,
		"SELECT aff_quota::double precision FROM user_affiliates WHERE user_id = $1", inviter.ID), 1e-9)
	require.InDelta(t, 5.5, querySingleFloat(t, txCtx, client,
		"SELECT balance::double precision FROM users WHERE id = $1", inviter.ID), 1e-9, "user balance must not be touched")

	records, _, err = repo.ListAffiliateRebateRecords(txCtx, service.AffiliateRecordFilter{
		Search:   invitee.Email,
		Page:     1,
		PageSize: 20,
		SortDesc: true,
	})
	require.NoError(t, err)
	require.Len(t, records, 1, "revoked rebates stay listed")
	require.NotNil(t, records[0].RevokedAt)
	require.Equal(t, int64(7), *records[0].RevokedBy)
	require.Equal(t, "开票订单", *records[0].RevokeReason)
	require.Nil(t, records[0].RevocableAmount)
}

// TestAffiliateRepository_RevokeAccrue_WritesOrderAudit 验证订单来源的返利被取消时，
// 同一事务内给订单补一条 AFFILIATE_REBATE_REVOKED 审计。
func TestAffiliateRepository_RevokeAccrue_WritesOrderAudit(t *testing.T) {
	ctx := context.Background()
	tx := testEntTx(t)
	txCtx := dbent.NewTxContext(ctx, tx)
	client := tx.Client()
	repo := NewAffiliateRepository(client, integrationDB)

	invitee := mustCreateAffiliateWithdrawUser(t, client, "revoke-order-invitee")
	inviter := mustCreateAffiliateWithdrawUser(t, client, "revoke-order-inviter")
	mustSeedAffiliateQuota(t, txCtx, client, inviter.ID, 5, 0, 5)
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	order, err := client.PaymentOrder.Create().
		SetUserID(invitee.ID).
		SetUserEmail(invitee.Email).
		SetUserName(invitee.Username).
		SetAmount(100).
		SetPayAmount(106).
		SetFeeRate(6).
		SetInvoiceRequested(true).
		SetRechargeCode("PAY-REVOKE-" + suffix).
		SetOutTradeNo("sub2_revoke_" + suffix).
		SetPaymentType(payment.TypeAlipay).
		SetPaymentTradeNo("trade-revoke-" + suffix).
		SetOrderType(payment.OrderTypeBalance).
		SetStatus(service.OrderStatusCompleted).
		SetExpiresAt(time.Now().Add(time.Hour)).
		SetClientIP("127.0.0.1").
		SetSrcHost("api.example.com").
		Save(txCtx)
	require.NoError(t, err)

	ledgerID := insertAffiliateAccrueLedger(t, txCtx, client, inviter.ID, invitee.ID, 20, "NULL", &order.ID)
	result, err := repo.RevokeAccrue(txCtx, ledgerID, 7, "开票订单")
	require.NoError(t, err)
	require.InDelta(t, 20.0, result.Amount, 1e-9)
	require.InDelta(t, 5.0, result.DeductedAmount, 1e-9)

	rows, err := client.QueryContext(txCtx, `
SELECT action, operator, detail
FROM payment_audit_logs
WHERE order_id = $1`, fmt.Sprintf("%d", order.ID))
	require.NoError(t, err)
	defer func() { _ = rows.Close() }()
	require.True(t, rows.Next(), "expected the order audit row")
	var action, operator, detail string
	require.NoError(t, rows.Scan(&action, &operator, &detail))
	require.Equal(t, "AFFILIATE_REBATE_REVOKED", action)
	require.Equal(t, "admin", operator)
	require.Contains(t, detail, fmt.Sprintf(`"ledgerId":%d`, ledgerID))
	require.Contains(t, detail, `"rebateAmount":20`)
	require.Contains(t, detail, `"deductedAmount":5`)
	require.Contains(t, detail, `"unrecoveredAmount":15`)
	require.Contains(t, detail, `"revokedBy":7`)
	require.Contains(t, detail, `"reason":"开票订单"`)
	require.False(t, rows.Next(), "one audit row per order")
}

// TestAffiliateRepository_RevokeAccrue_RejectsUnknownAndNonAccrueLedger 验证流水不存在、
// ID 非正或不是返利入账时按不存在处理，不改动任何额度。
func TestAffiliateRepository_RevokeAccrue_RejectsUnknownAndNonAccrueLedger(t *testing.T) {
	ctx := context.Background()
	tx := testEntTx(t)
	txCtx := dbent.NewTxContext(ctx, tx)
	client := tx.Client()
	repo := NewAffiliateRepository(client, integrationDB)

	inviter := mustCreateAffiliateWithdrawUser(t, client, "revoke-reject")
	mustSeedAffiliateQuota(t, txCtx, client, inviter.ID, 20, 0, 30)

	transferID := insertReturningID(t, txCtx, client, `
INSERT INTO user_affiliate_ledger (user_id, action, amount, created_at, updated_at)
VALUES ($1, 'transfer', 5, NOW(), NOW())
RETURNING id`, inviter.ID)

	for _, ledgerID := range []int64{0, -1, 999999999, transferID} {
		_, err := repo.RevokeAccrue(txCtx, ledgerID, 7, "")
		require.ErrorIs(t, err, service.ErrAffiliateRebateNotFound, "ledger %d", ledgerID)
	}

	require.InDelta(t, 20.0, querySingleFloat(t, txCtx, client,
		"SELECT aff_quota::double precision FROM user_affiliates WHERE user_id = $1", inviter.ID), 1e-9)
	require.InDelta(t, 30.0, querySingleFloat(t, txCtx, client,
		"SELECT aff_history_quota::double precision FROM user_affiliates WHERE user_id = $1", inviter.ID), 1e-9)
}
