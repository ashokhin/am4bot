package bot

import (
	"slices"
	"testing"

	"github.com/chromedp/chromedp"

	"github.com/ashokhin/am4bot/internal/config"
	"github.com/ashokhin/am4bot/internal/metrics"
)

func TestMaintenancePlansEachOperationOnce(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		page        string
		wantOrders  []string
		wantBalance float64
		wantTabs    int // how often the list is opened, 0 for any
	}{
		{
			name:        "despite lost clicks and re-rendered rows",
			page:        "maintenance.html",
			wantOrders:  []string{"a-check $1,000", "repair 20", "modify AB-2 3", "modify AB-3 3"},
			wantBalance: 100_000 - 1_000 - 2_000 - 2*3_000,
		},
		{
			name:        "with every aircraft in flight there is nothing to modify",
			page:        "maintenance.html?base=0",
			wantOrders:  []string{"a-check $1,000", "repair 20"},
			wantBalance: 100_000 - 1_000 - 2_000,
		},
		{
			name:        "an aircraft that has just left is skipped at once",
			page:        "maintenance.html?departs",
			wantOrders:  []string{"a-check $1,000", "repair 20", "modify AB-2 3"},
			wantBalance: 100_000 - 1_000 - 2_000 - 3_000,
			// A-Check 2 (lost click), repair 1, list 1, AB-2 2 (lost click), AB-3 1
			wantTabs: 7,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctx := browserAt(t, tt.page)

			b := &Bot{
				Conf:              &config.Config{AircraftWearPercent: "20", AircraftMaxHoursToCheck: 24, AircraftModifyLimit: 2},
				AccountBalance:    100_000,
				BudgetMoney:       BudgetType{Maintenance: 50_000},
				PrometheusMetrics: *metrics.New(),
			}

			if err := b.maintenance(ctx); err != nil {
				t.Fatalf("maintenance() error = %v", err)
			}

			orders, err := chromedp.Run(ctx, chromedp.Evaluate[[]string](`window.orders`))
			if err != nil {
				t.Fatalf("reading orders: %v", err)
			}

			if !slices.Equal(orders, tt.wantOrders) {
				t.Errorf("orders = %q, want %q", orders, tt.wantOrders)
			}

			if b.AccountBalance != tt.wantBalance {
				t.Errorf("balance = %v, want %v", b.AccountBalance, tt.wantBalance)
			}

			tabs, err := chromedp.Run(ctx, chromedp.Evaluate[int](`window.tabClicks`))
			if err != nil {
				t.Fatalf("reading the clicks: %v", err)
			}

			if tt.wantTabs != 0 && tabs != tt.wantTabs {
				t.Errorf("the list was opened %d times, want %d", tabs, tt.wantTabs)
			}
		})
	}
}
