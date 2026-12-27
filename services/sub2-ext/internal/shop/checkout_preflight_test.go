package shop

import (
	"context"
	"testing"
	"time"

	"github.com/Turtle-Li/sub2-ext/internal/config"
	"github.com/Turtle-Li/sub2-ext/internal/shopaction"
	"github.com/stretchr/testify/require"
)

type checkoutGateway struct {
	shopDaypassGateway
	onRequest func()
}

func (g checkoutGateway) ReadyRenewal(context.Context, int) error { g.onRequest(); return nil }
func (g checkoutGateway) ReadyCards(context.Context, int) error   { g.onRequest(); return nil }
func (g checkoutGateway) BuyerCards(context.Context, shopDaypassCardQuery) (*shopDaypassCardList, error) {
	g.onRequest()
	return &shopDaypassCardList{}, nil
}

func TestDaypassPrepareReleasesConnectionAndRechecksRevisionPG(t *testing.T) {
	s, _, _ := newPGFixture(t)
	ctx := t.Context()
	integration := shopaction.Integration{ID: "fixture-daypass", Version: 1, Adapter: shopaction.Native, Endpoint: "http://100.64.0.10:9000", Enabled: true}
	s.actionsCfg = config.ShopActionsConfig{Enabled: true, Integrations: []shopaction.Integration{integration}}
	s.daypassCfg = config.ShopDaypassConfig{Enabled: true, ProductID: 1}
	calls := 0
	change := false
	s.daypass = checkoutGateway{onRequest: func() {
		calls++
		require.Zero(t, s.db.Stat().AcquiredConns(), "checkout pinned a connection during a remote request")
		if change {
			change = false
			// A separate writer must be able to commit while /ready is in flight.
			writeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
			defer cancel()
			_, err := s.db.Exec(writeCtx, "UPDATE shop_products SET revision=revision+1 WHERE id=1")
			require.NoError(t, err)
		}
	}}
	p, err := s.SaveProduct(ctx, 0, ShopProduct{Name: "Daypass", Enabled: true, FulfillmentMode: ShopAccountDelivery, DefaultSKUID: "d1", SKUs: []ShopSKU{{ID: "d1", Price: 7, DurationValue: 1, DurationUnit: "day", Enabled: true, Concurrency: 2}}, PaymentActions: []shopaction.Binding{{Adapter: shopaction.Native, IntegrationRef: integration.ID, IntegrationVersion: 1}}})
	require.NoError(t, err)
	req := PrepareRequest{CheckoutSelection{OutTradeNo: "first", UserID: 7, ProductID: p.ID, ProductRevision: p.Revision, SKU: &ShopSKUSelection{ID: "d1"}, Daypass: &shopaction.DaypassCardSelection{Action: "new"}}, "alipay"}
	calls = 0
	result, err := s.Prepare(ctx, req)
	require.NoError(t, err)
	require.Equal(t, 3, calls)
	same, err := s.Prepare(ctx, req)
	require.NoError(t, err)
	require.Equal(t, result, same)
	require.Equal(t, 3, calls)
	req.PaymentType = "wxpay"
	_, err = s.Prepare(ctx, req)
	require.Equal(t, checkoutConflict(), err)
	require.Equal(t, 3, calls)
	req.OutTradeNo = "changed"
	change = true
	_, err = s.Prepare(ctx, req)
	require.Equal(t, shopConflict(), err)
	var count int
	require.NoError(t, s.db.QueryRow(ctx, "SELECT count(*) FROM ext_shop_checkout_intents WHERE out_trade_no='changed'").Scan(&count))
	require.Zero(t, count)
}
