package bot

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	dto "github.com/prometheus/client_model/go"

	"github.com/ashokhin/am4bot/internal/config"
	"github.com/ashokhin/am4bot/internal/metrics"
)

// chromeForTests finds a Chrome or Chromium binary to drive, or skips
// the test when there is none. AM4BOT_TEST_CHROME overrides the lookup.
func chromeForTests(t *testing.T) string {
	t.Helper()

	if path := os.Getenv("AM4BOT_TEST_CHROME"); path != "" {
		return path
	}

	for _, name := range []string{"google-chrome", "google-chrome-stable", "chromium", "chromium-browser"} {
		if path, err := exec.LookPath(name); err == nil {
			return path
		}
	}

	t.Skip("no Chrome found; set AM4BOT_TEST_CHROME to run browser tests")

	return ""
}

// browserAt opens a headless Chrome tab on the fixture page under
// testdata/ and returns its context.
func browserAt(t *testing.T, fixture string) context.Context {
	t.Helper()

	files := http.FileServer(http.Dir("testdata"))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// alliance_detail.php would be offered as a download otherwise.
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		files.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)

	opts := append(chromedp.DefaultExecAllocatorOptions[:],
		chromedp.ExecPath(chromeForTests(t)),
		chromedp.NoSandbox,
	)

	allocCtx, cancelAlloc := chromedp.NewExecAllocator(context.Background(), opts...)
	t.Cleanup(cancelAlloc)

	ctx, cancelTab := chromedp.NewContext(allocCtx)
	t.Cleanup(cancelTab)

	ctx, cancelTimeout := context.WithTimeout(ctx, 2*time.Minute)
	t.Cleanup(cancelTimeout)

	if err := chromedp.Do(ctx, chromedp.Navigate(srv.URL+"/"+fixture)); err != nil {
		t.Fatalf("opening %s: %v", fixture, err)
	}

	return ctx
}

func TestFuelBuysOnlyWhatThePlanAllows(t *testing.T) {
	t.Parallel()

	ctx := browserAt(t, "fuel.html")

	b := &Bot{
		Conf:              &config.Config{FuelCriticalPercent: 20, FuelPrice: config.Price{Fuel: 700, Co2: 130}},
		AccountBalance:    10_000_000,
		BudgetMoney:       BudgetType{Fuel: 8_000_000},
		PrometheusMetrics: *metrics.New(),
	}

	if err := b.fuel(ctx); err != nil {
		t.Fatalf("fuel() error = %v", err)
	}

	type purchase struct {
		Type   string `json:"type"`
		Amount string `json:"amount"`
	}

	purchases, err := chromedp.Run(ctx, chromedp.Evaluate[[]purchase](`window.purchases`))
	if err != nil {
		t.Fatalf("reading purchases: %v", err)
	}

	closed, err := chromedp.Run(ctx, chromedp.Evaluate[bool](`window.popupClosed === true`))
	if err != nil {
		t.Fatalf("reading pop-up state: %v", err)
	}

	// Fuel: $650 is under the $700 good price, 9M to fill costs 5.85M of
	// the 8M budget. CO2: $150 is over the $130 good price and the tank
	// is half full, so it waits for a better price.
	if len(purchases) != 1 || purchases[0].Type != "fuel" || purchases[0].Amount != "9000000" {
		t.Fatalf("purchases = %+v, want one fuel purchase of 9000000", purchases)
	}

	if b.BudgetMoney.Fuel != 2_150_000 || b.AccountBalance != 4_150_000 {
		t.Errorf("after buying: fuel budget %v, balance %v; want 2150000 and 4150000", b.BudgetMoney.Fuel, b.AccountBalance)
	}

	if !closed {
		t.Error("fuel() left the pop-up open")
	}
}

// Both tabs show their price in the same place, so after a lost click the bot
// would take the price of fuel for the one of CO2.
func TestFuelReadsCo2FromItsOwnTab(t *testing.T) {
	t.Parallel()

	ctx := browserAt(t, "fuel.html?lost-click")
	b := botWithBudget(&config.Config{}, 0)

	if err := b.fuel(ctx); err != nil {
		t.Fatalf("fuel() error = %v", err)
	}

	for fuelType, want := range map[string]float64{"fuel": 650, "co2": 150} {
		var m dto.Metric
		if err := b.PrometheusMetrics.FuelPrice.WithLabelValues(fuelType).Write(&m); err != nil {
			t.Fatal(err)
		}

		if got := m.GetGauge().GetValue(); got != want {
			t.Errorf("price of %s = %v, want %v", fuelType, got, want)
		}
	}
}

// A second click on the close button would wait for it to reappear, using up
// the time the services after this one need.
func TestClaimRewardsClosesThePopupOnce(t *testing.T) {
	t.Parallel()

	ctx := browserAt(t, "bonus.html")

	start := time.Now()

	if err := (&Bot{}).claimRewards(ctx); err != nil {
		t.Fatalf("claimRewards() error = %v", err)
	}

	if elapsed := time.Since(start); elapsed > 20*time.Second {
		t.Errorf("claimRewards() took %v, so it waited on a closed pop-up", elapsed)
	}

	got, err := chromedp.Run(ctx, chromedp.Evaluate[[]any](`[window.claims, window.popupClosed === true]`))
	if err != nil {
		t.Fatalf("reading the page state: %v", err)
	}

	if len(got) != 2 || got[0] != 1.0 || got[1] != true {
		t.Errorf("claims and closed = %v, want [1 true]", got)
	}
}
