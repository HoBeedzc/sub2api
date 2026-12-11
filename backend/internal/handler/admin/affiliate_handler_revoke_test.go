package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type revokeAccrueCall struct {
	ledgerID  int64
	revokedBy int64
	reason    string
}

type revokeAccrueRepoStub struct {
	service.AffiliateRepository
	calls  []revokeAccrueCall
	result *service.AffiliateRevokeResult
	err    error
}

func (s *revokeAccrueRepoStub) RevokeAccrue(_ context.Context, ledgerID, revokedBy int64, reason string) (*service.AffiliateRevokeResult, error) {
	s.calls = append(s.calls, revokeAccrueCall{ledgerID: ledgerID, revokedBy: revokedBy, reason: reason})
	return s.result, s.err
}

type affiliateHandlerResponse struct {
	Code   int             `json:"code"`
	Reason string          `json:"reason"`
	Data   json.RawMessage `json:"data"`
}

// performRevokeRebate 以管理员 adminID（0 表示上下文里没有登录态）取消流水 ledgerID。
// body 为空时不带请求体。
func performRevokeRebate(t *testing.T, repo *revokeAccrueRepoStub, ledgerID, body string, adminID int64) (*httptest.ResponseRecorder, affiliateHandlerResponse) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		if adminID > 0 {
			c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: adminID})
		}
		c.Next()
	})
	handler := NewAffiliateHandler(service.NewAffiliateService(repo, nil, nil, nil), nil)
	router.POST("/api/v1/admin/affiliates/rebates/:id/revoke", handler.RevokeRebate)

	var reqBody io.Reader
	if body != "" {
		reqBody = bytes.NewBufferString(body)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/affiliates/rebates/"+ledgerID+"/revoke", reqBody)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	var resp affiliateHandlerResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	return rec, resp
}

// TestAffiliateHandlerRevokeRebate_Success 验证取消返利把路径中的流水 ID、去除空白后的
// 原因与当前管理员 ID 交给仓储，并返回取消结果。
func TestAffiliateHandlerRevokeRebate_Success(t *testing.T) {
	repo := &revokeAccrueRepoStub{result: &service.AffiliateRevokeResult{
		LedgerID:          9,
		UserID:            42,
		Amount:            10,
		DeductedAmount:    4,
		UnrecoveredAmount: 6,
	}}
	rec, resp := performRevokeRebate(t, repo, "9", `{"reason":"  开票订单不返利  "}`, 7)

	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, 0, resp.Code)
	var data service.AffiliateRevokeResult
	require.NoError(t, json.Unmarshal(resp.Data, &data))
	require.Equal(t, int64(9), data.LedgerID)
	require.Equal(t, int64(42), data.UserID)

	require.Equal(t, []revokeAccrueCall{{ledgerID: 9, revokedBy: 7, reason: "开票订单不返利"}}, repo.calls)
}

// TestAffiliateHandlerRevokeRebate_ReasonIsOptional 验证不带请求体（Content-Length 为 0）
// 与分块传输（Content-Length 未知）的请求都按无原因取消。
func TestAffiliateHandlerRevokeRebate_ReasonIsOptional(t *testing.T) {
	repo := &revokeAccrueRepoStub{result: &service.AffiliateRevokeResult{LedgerID: 9}}
	rec, _ := performRevokeRebate(t, repo, "9", "", 0)
	require.Equal(t, http.StatusOK, rec.Code)

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.POST("/api/v1/admin/affiliates/rebates/:id/revoke", NewAffiliateHandler(service.NewAffiliateService(repo, nil, nil, nil), nil).RevokeRebate)
	chunked := httptest.NewRequest(http.MethodPost, "/api/v1/admin/affiliates/rebates/9/revoke", bytes.NewBufferString(`{}`))
	chunked.ContentLength = -1
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, chunked)
	require.Equal(t, http.StatusOK, rec.Code)

	require.Equal(t, []revokeAccrueCall{{ledgerID: 9, revokedBy: 0, reason: ""}, {ledgerID: 9, revokedBy: 0, reason: ""}}, repo.calls)
}

// TestAffiliateHandlerRevokeRebate_RejectsBadRequests 验证非法流水 ID、非法 JSON 与超长原因
// 在进入仓储前以 400 拒绝。
func TestAffiliateHandlerRevokeRebate_RejectsBadRequests(t *testing.T) {
	cases := []struct {
		name       string
		ledgerID   string
		body       string
		wantReason string
	}{
		{name: "non-numeric ledger id", ledgerID: "abc", body: `{}`},
		{name: "non-positive ledger id", ledgerID: "0", body: `{}`},
		{name: "malformed json", ledgerID: "9", body: `{"reason":`},
		{
			name:       "reason too long",
			ledgerID:   "9",
			body:       `{"reason":"` + strings.Repeat("因", service.AffiliateRevokeReasonMaxLength+1) + `"}`,
			wantReason: "AFFILIATE_REVOKE_REASON_TOO_LONG",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := &revokeAccrueRepoStub{}
			rec, resp := performRevokeRebate(t, repo, tc.ledgerID, tc.body, 7)

			require.Equal(t, http.StatusBadRequest, rec.Code)
			if tc.wantReason != "" {
				require.Equal(t, tc.wantReason, resp.Reason)
			}
			require.Empty(t, repo.calls)
		})
	}
}

// TestAffiliateHandlerRevokeRebate_RepositoryRejections 验证流水不存在以 404、重复取消以
// 409 返回，前端据错误码提示。
func TestAffiliateHandlerRevokeRebate_RepositoryRejections(t *testing.T) {
	cases := []struct {
		err        error
		wantStatus int
		wantReason string
	}{
		{err: service.ErrAffiliateRebateNotFound, wantStatus: http.StatusNotFound, wantReason: "AFFILIATE_REBATE_NOT_FOUND"},
		{err: service.ErrAffiliateRebateAlreadyRevoked, wantStatus: http.StatusConflict, wantReason: "AFFILIATE_REBATE_ALREADY_REVOKED"},
	}
	for _, tc := range cases {
		t.Run(tc.wantReason, func(t *testing.T) {
			repo := &revokeAccrueRepoStub{err: tc.err}
			rec, resp := performRevokeRebate(t, repo, "9", `{}`, 7)

			require.Equal(t, tc.wantStatus, rec.Code)
			require.Equal(t, tc.wantReason, resp.Reason)
			require.Len(t, repo.calls, 1)
		})
	}
}
