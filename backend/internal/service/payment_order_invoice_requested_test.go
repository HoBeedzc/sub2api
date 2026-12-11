//go:build unit

package service

import (
	"context"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/payment"
	"github.com/stretchr/testify/require"
)

// TestCreateOrderInTx_PersistsInvoiceRequested 验证下单时的开票意愿落到订单上：
// 履约据此判断开票订单不产生邀请返利，未勾选时保持 false。
func TestCreateOrderInTx_PersistsInvoiceRequested(t *testing.T) {
	ctx := context.Background()
	client := newPaymentConfigServiceTestClient(t)

	user, err := client.User.Create().
		SetEmail("invoice-requested@example.com").
		SetPasswordHash("hash").
		SetUsername("invoice-requested-user").
		Save(ctx)
	require.NoError(t, err)

	svc := &PaymentService{entClient: client}
	cfg := &PaymentConfig{MaxPendingOrders: 3, OrderTimeoutMin: 30}
	for _, tc := range []struct {
		name             string
		invoiceRequested bool
	}{
		{name: "invoice requested", invoiceRequested: true},
		{name: "no invoice requested", invoiceRequested: false},
	} {
		order, err := svc.createOrderInTx(
			ctx,
			CreateOrderRequest{
				UserID:           user.ID,
				PaymentType:      payment.TypeAlipay,
				OrderType:        payment.OrderTypeBalance,
				ClientIP:         "127.0.0.1",
				SrcHost:          "app.example.com",
				InvoiceRequested: tc.invoiceRequested,
			},
			&User{ID: user.ID, Email: user.Email, Username: user.Username},
			nil,
			cfg,
			88,
			88,
			0,
			88,
			0,
			nil,
		)
		require.NoError(t, err)

		persisted, err := client.PaymentOrder.Get(ctx, order.ID)
		require.NoError(t, err)
		require.Equal(t, tc.invoiceRequested, persisted.InvoiceRequested, tc.name)
	}
}
