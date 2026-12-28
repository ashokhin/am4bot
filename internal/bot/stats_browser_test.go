package bot

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/ashokhin/am4bot/internal/config"
	"github.com/ashokhin/am4bot/internal/metrics"
	"github.com/ashokhin/am4bot/internal/utils"
)

// published returns the values of the bot's metrics whose name starts with
// one of the prefixes, keyed by name and label values: "am4_ac_status in_flight".
func published(t *testing.T, b *Bot, prefixes ...string) map[string]float64 {
	t.Helper()

	registry := prometheus.NewRegistry()
	b.PrometheusMetrics.RegisterMetrics(registry)

	families, err := registry.Gather()
	if err != nil {
		t.Fatal(err)
	}

	values := make(map[string]float64)

	for _, family := range families {
		if !slices.ContainsFunc(prefixes, func(prefix string) bool { return strings.HasPrefix(family.GetName(), prefix) }) {
			continue
		}

		for _, metric := range family.GetMetric() {
			key := family.GetName()
			for _, label := range metric.GetLabel() {
				key += " " + label.GetValue()
			}

			values[key] = metric.GetGauge().GetValue()
		}
	}

	return values
}

// wantPublished compares the metrics with those wanted.
func wantPublished(t *testing.T, got, want map[string]float64) {
	t.Helper()

	if !maps.Equal(got, want) {
		t.Errorf("metrics = %v\nwant      %v", got, want)
	}
}

// wantPopupClosed fails the test if the fixture's pop-up is still open: the
// next service could not click anything behind it.
func wantPopupClosed(t *testing.T, ctx context.Context) {
	t.Helper()

	closed, err := chromedp.Run(ctx, chromedp.Evaluate[bool](`window.popupClosed === true`))
	if err != nil {
		t.Fatalf("reading pop-up state: %v", err)
	}

	if !closed {
		t.Error("the pop-up was left open")
	}
}

func TestCompanyStatsReadsEveryValue(t *testing.T) {
	t.Parallel()

	ctx := browserAt(t, "overview.html")
	b := &Bot{Conf: &config.Config{}, PrometheusMetrics: *metrics.New()}

	if err := b.companyStats(ctx); err != nil {
		t.Fatalf("companyStats() error = %v", err)
	}

	wantPublished(t, published(t, b, "am4_company_", "am4_ac_", "am4_stats_"), map[string]float64{
		"am4_company_reputation airline":                  90,
		"am4_company_reputation cargo":                    88,
		"am4_ac_fleet_size":                               1406,
		"am4_ac_status pending_delivery":                  4,
		"am4_ac_routes":                                   1400,
		"am4_company_hubs":                                7,
		"am4_ac_status pending_maintenance":               24,
		"am4_ac_hangar_capacity":                          1415,
		"am4_ac_status in_flight":                         381,
		"am4_ac_status wo_route":                          2,
		"am4_company_share_value":                         8224.97,
		"am4_stats_flights_operated_total":                346_101,
		"am4_stats_passengers_transported_total economy":  15_283_830,
		"am4_stats_passengers_transported_total business": 4_010_239,
		"am4_stats_passengers_transported_total first":    2_275_740,
		"am4_stats_cargo_transported_total large":         636_211_000,
		"am4_stats_cargo_transported_total heavy":         635_925_000,
	})
	wantPopupClosed(t, ctx)
}

func TestAllianceStats(t *testing.T) {
	t.Parallel()

	own := map[string]float64{
		"am4_alliance_contributed_total":   19_394_448,
		"am4_alliance_contributed_per_day": 66_074,
		"am4_alliance_flights_total":       262_881,
		"am4_alliance_season_money":        2_031,
	}

	// Labels are sorted by name: alliance_id, alliance_name, member name, uid.
	alpha, bravo := " 7 Test Alliance Alpha 11", " 7 Test Alliance Bravo 22"
	withMembers := map[string]float64{
		"am4_alliance_member_share_price" + alpha:         1547.3,
		"am4_alliance_member_contributed_total" + alpha:   3_000_000,
		"am4_alliance_member_contributed_per_day" + alpha: 12_000,
		"am4_alliance_member_season_money" + alpha:        500,
		"am4_alliance_member_flights_total" + alpha:       9_100,
		// not on the stock market
		"am4_alliance_member_share_price" + bravo:         -1,
		"am4_alliance_member_contributed_total" + bravo:   40_000,
		"am4_alliance_member_contributed_per_day" + bravo: 900,
		"am4_alliance_member_season_money" + bravo:        0,
		"am4_alliance_member_flights_total" + bravo:       120,
	}
	maps.Copy(withMembers, own)

	tests := []struct {
		name string
		page string
		ids  []string
		want map[string]float64
	}{
		{name: "own contribution", page: "alliance.html", want: own},
		{name: "and the members of an alliance", page: "alliance.html", ids: []string{"7"}, want: withMembers},
		{name: "not in an alliance", page: "alliance.html?no-alliance", want: map[string]float64{}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctx := browserAt(t, tt.page)

			url, err := chromedp.Run(ctx, chromedp.Location())
			if err != nil {
				t.Fatal(err)
			}

			base, _, _ := strings.Cut(url, "alliance.html")
			b := &Bot{Conf: &config.Config{Url: base, AllianceIDs: tt.ids}, PrometheusMetrics: *metrics.New()}

			// Reading a member without a share price "fails" on every run,
			// so it must not be worth a snapshot.
			ctx = utils.OnFailure(ctx, func(err error) { t.Errorf("a step was reported as failed: %v", err) })

			if err := b.allianceStats(ctx); err != nil {
				t.Fatalf("allianceStats() error = %v", err)
			}

			wantPublished(t, published(t, b, "am4_alliance_"), tt.want)
			wantPopupClosed(t, ctx)
		})
	}
}

// Morale goes back to 100% without the salary ending up higher than before,
// and only for the staff that needs it.
func TestStaffMoraleIsRestoredForTheSameSalary(t *testing.T) {
	t.Parallel()

	for _, page := range []string{"company.html", "company.html?lost-click"} {
		t.Run(page, func(t *testing.T) {
			t.Parallel()

			ctx := browserAt(t, page)
			b := &Bot{Conf: &config.Config{}, PrometheusMetrics: *metrics.New()}

			if err := b.staffMorale(ctx); err != nil {
				t.Fatalf("staffMorale() error = %v", err)
			}

			wantOrders := []string{
				"crew up", "crew up", "crew up", "crew down", "crew down", "crew down",
				"crew up", "crew down", "crew up",
			}
			if orders := pageOrders(t, ctx); !slices.Equal(orders, wantOrders) {
				t.Errorf("clicks = %q, want %q", orders, wantOrders)
			}

			morale, err := chromedp.Run(ctx, chromedp.Evaluate[float64](`staff.crew.morale`))
			if err != nil || morale != 100 {
				t.Errorf("crew morale = %v (error %v), want 100", morale, err)
			}

			wantPublished(t, published(t, b, "am4_company_"), map[string]float64{
				"am4_company_rank":                     1979,
				"am4_company_training_points":          4,
				"am4_company_staff_salary pilots":      200,
				"am4_company_staff_salary crew":        150,
				"am4_company_staff_salary engineers":   250,
				"am4_company_staff_salary technicians": 225,
			})
			wantPopupClosed(t, ctx)
		})
	}
}

func TestSignIn(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		page          string
		password      string
		wantErr       string
		wantSaved     bool
		wantSubmitted []string
	}{
		{name: "with a saved session", page: "signin.html?signed-in", password: "right", wantSaved: true, wantSubmitted: []string{"", "", ""}},
		{name: "with the password", page: "signin.html", password: "right", wantSubmitted: []string{"player@example.com", "right", "true"}},
		{name: "with a wrong password", page: "signin.html", password: "wrong", wantErr: "login failed", wantSubmitted: []string{"player@example.com", "wrong", "true"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctx := browserAt(t, tt.page)

			url, err := chromedp.Run(ctx, chromedp.Location())
			if err != nil {
				t.Fatal(err)
			}

			path := filepath.Join(t.TempDir(), "config.yaml")
			if err := os.WriteFile(path, []byte("url: "+url+"\nusername: player@example.com\npassword: "+tt.password+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}

			conf, err := config.New(path)
			if err != nil {
				t.Fatal(err)
			}

			b := &Bot{Conf: conf, PrometheusMetrics: *metrics.New()}

			err = b.signIn(ctx)
			if tt.wantErr == "" && err != nil || tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)) {
				t.Fatalf("signIn() error = %v, want %q", err, tt.wantErr)
			}

			if b.HasValidCookies != tt.wantSaved {
				t.Errorf("HasValidCookies = %v, want %v", b.HasValidCookies, tt.wantSaved)
			}

			submitted, err := chromedp.Run(ctx, chromedp.Evaluate[[]string](`['user', 'password', 'remember'].map((key) => localStorage.getItem(key) ?? '')`))
			if err != nil {
				t.Fatal(err)
			}

			if !slices.Equal(submitted, tt.wantSubmitted) {
				t.Errorf("submitted = %q, want %q", submitted, tt.wantSubmitted)
			}

			if tt.wantErr != "" {
				return
			}

			wantPublished(t, published(t, b, "am4_company_money"), map[string]float64{
				"am4_company_money Airline account": 1_000_000,
				"am4_company_money Savings":         250_000,
			})

			// the default shares of the airline account
			got := []int{int(b.AccountBalance), int(b.BudgetMoney.Maintenance), int(b.BudgetMoney.Marketing), int(b.BudgetMoney.Fuel)}
			if want := []int{1_000_000, 300_000, 700_000, 700_000}; !slices.Equal(got, want) {
				t.Errorf("balance and budget for maintenance, marketing, fuel = %v, want %v", got, want)
			}

			wantPopupClosed(t, ctx)
		})
	}
}
