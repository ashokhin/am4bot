package bot

import (
	"context"
	"slices"
	"testing"

	"github.com/chromedp/chromedp"
	dto "github.com/prometheus/client_model/go"

	"github.com/ashokhin/am4bot/internal/config"
	"github.com/ashokhin/am4bot/internal/metrics"
)

// botWithBudget returns a Bot that may spend budget in every category.
func botWithBudget(conf *config.Config, budget float64) *Bot {
	return &Bot{
		Conf:              conf,
		AccountBalance:    1_000_000,
		BudgetMoney:       BudgetType{Maintenance: budget, Marketing: budget, Fuel: budget},
		PrometheusMetrics: *metrics.New(),
	}
}

// pageOrders reads what the fixture page was asked to pay for.
func pageOrders(t *testing.T, ctx context.Context) []string {
	t.Helper()

	orders, err := chromedp.Run(ctx, chromedp.Evaluate[[]string](`window.orders`))
	if err != nil {
		t.Fatalf("reading orders: %v", err)
	}

	return orders
}

func TestHubsRepairsLoungesThenBuysCatering(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		page       string
		budget     float64
		wantOrders []string
		wantSpent  float64
	}{
		{
			name:   "up to the limit of hubs",
			page:   "hubs.html",
			budget: 100_000,
			wantOrders: []string{
				"repair AAA, ALPHA", "repair CCC, CHARLIE",
				"catering AAA, ALPHA 168 20000", "catering CCC, CHARLIE 168 20000",
			},
			wantSpent: 2*1_000 + 2*5_000,
		},
		{
			name:   "once each when the game ignores clicks",
			page:   "hubs.html?lost-navigation",
			budget: 100_000,
			wantOrders: []string{
				"repair AAA, ALPHA", "repair CCC, CHARLIE",
				"catering AAA, ALPHA 168 20000", "catering CCC, CHARLIE 168 20000",
			},
			wantSpent: 2*1_000 + 2*5_000,
		},
		{
			name:       "only what the budget covers",
			page:       "hubs.html",
			budget:     1_500,
			wantOrders: []string{"repair AAA, ALPHA"},
			wantSpent:  1_000,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctx := browserAt(t, tt.page)
			b := botWithBudget(&config.Config{
				RepairLounges: true, BuyCateringIfMissing: true, HubsMaintenanceLimit: 2,
				CateringDurationHours: "168", CateringAmountOption: "20000",
			}, tt.budget)

			if err := b.hubs(ctx); err != nil {
				t.Fatalf("hubs() error = %v", err)
			}

			if orders := pageOrders(t, ctx); !slices.Equal(orders, tt.wantOrders) {
				t.Errorf("orders = %q, want %q", orders, tt.wantOrders)
			}

			if spent := 1_000_000 - b.AccountBalance; spent != tt.wantSpent {
				t.Errorf("spent = %v, want %v", spent, tt.wantSpent)
			}
		})
	}
}

func TestMarketingStartsOnlyMissingAffordableCampaigns(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		page       string
		wantOrders []string
		wantSpent  float64
	}{
		{name: "both missing ones", page: "marketing.html", wantOrders: []string{"Airline reputation 6", "Eco friendly 12"}, wantSpent: 5_000},
		{name: "not one over the budget", page: "marketing.html?expensive-eco", wantOrders: []string{"Airline reputation 6"}, wantSpent: 3_000},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctx := browserAt(t, tt.page)
			b := botWithBudget(&config.Config{}, 10_000)

			if err := b.marketingCompanies(ctx); err != nil {
				t.Fatalf("marketingCompanies() error = %v", err)
			}

			// campaigns are kept in a map, so they start in any order
			orders := pageOrders(t, ctx)
			slices.Sort(orders)

			if !slices.Equal(orders, tt.wantOrders) {
				t.Errorf("orders = %q, want %q", orders, tt.wantOrders)
			}

			if spent := 1_000_000 - b.AccountBalance; spent != tt.wantSpent {
				t.Errorf("spent = %v, want %v", spent, tt.wantSpent)
			}

			var m dto.Metric
			if err := b.PrometheusMetrics.MarketingCompanyDurationSeconds.WithLabelValues("Cargo reputation").Write(&m); err != nil {
				t.Fatal(err)
			}

			if got := m.GetGauge().GetValue(); got != 36_000 {
				t.Errorf("remaining cargo campaign = %v s, want 36000", got)
			}
		})
	}
}
