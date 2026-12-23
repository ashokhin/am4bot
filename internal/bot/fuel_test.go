package bot

import (
	"testing"

	"github.com/ashokhin/am4bot/internal/config"
	"github.com/ashokhin/am4bot/internal/model"
)

func TestPlanFuelPurchase(t *testing.T) {
	const goodPrice, critical = 700.0, 20.0

	tests := []struct {
		name       string
		fuel       model.Fuel
		budget     float64
		wantReason fuelPlanReason
		wantAmount float64
		wantCost   float64
	}{
		{
			name:       "good price within budget",
			fuel:       model.Fuel{Price: 650, Holding: 3_000_000, Capacity: 12_000_000},
			budget:     8_000_000,
			wantReason: fuelBuyGoodPrice,
			wantAmount: 9_000_000,
			wantCost:   5_850_000,
		},
		{
			name:       "price exactly at the good price",
			fuel:       model.Fuel{Price: 700, Holding: 6_000_000, Capacity: 12_000_000},
			budget:     10_000_000,
			wantReason: fuelBuyGoodPrice,
			wantAmount: 6_000_000,
			wantCost:   4_200_000,
		},
		{
			name:       "too expensive",
			fuel:       model.Fuel{Price: 701, Holding: 6_000_000, Capacity: 12_000_000},
			budget:     100_000_000,
			wantReason: fuelSkipTooExpensive,
			wantAmount: 6_000_000,
			wantCost:   4_206_000,
		},
		{
			name:       "good price but over budget",
			fuel:       model.Fuel{Price: 500, Holding: 6_000_000, Capacity: 12_000_000},
			budget:     2_999_999,
			wantReason: fuelSkipOverBudget,
			wantAmount: 6_000_000,
			wantCost:   3_000_000,
		},
		{
			name:       "critical level buys at any price and budget",
			fuel:       model.Fuel{Price: 3000, Holding: 2_400_000, Capacity: 12_000_000},
			budget:     0,
			wantReason: fuelBuyCritical,
			wantAmount: 9_600_000,
			wantCost:   28_800_000,
		},
		{
			name:       "just above the critical level follows the normal rules",
			fuel:       model.Fuel{Price: 3000, Holding: 2_400_001, Capacity: 12_000_000},
			budget:     100_000_000,
			wantReason: fuelSkipTooExpensive,
			wantAmount: 9_599_999,
			wantCost:   28_799_997,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := planFuelPurchase(tt.fuel, goodPrice, critical, tt.budget)

			if got.reason != tt.wantReason || got.amount != tt.wantAmount || got.cost != tt.wantCost {
				t.Errorf("planFuelPurchase() = %+v, want reason %d, amount %v, cost %v",
					got, tt.wantReason, tt.wantAmount, tt.wantCost)
			}
		})
	}
}

func TestIsFuelFull(t *testing.T) {
	tests := []struct {
		capacity, holding float64
		want              bool
	}{
		{12_000_000, 12_000_000, true},
		{12_000_000, 11_999_001, true},
		{12_000_000, 11_999_000, false},
		{12_000_000, 0, false},
	}

	for _, tt := range tests {
		if got := isFuelFull(tt.capacity, tt.holding); got != tt.want {
			t.Errorf("isFuelFull(%v, %v) = %v, want %v", tt.capacity, tt.holding, got, tt.want)
		}
	}
}

func TestCalcBudgetAndDeduct(t *testing.T) {
	b := &Bot{Conf: &config.Config{}, AccountBalance: 10_000_000}
	b.Conf.BudgetPercent.Maintenance = 40
	b.Conf.BudgetPercent.Marketing = 60
	b.Conf.BudgetPercent.Fuel = 80

	b.calcBudget()

	want := BudgetType{Maintenance: 4_000_000, Marketing: 6_000_000, Fuel: 8_000_000}
	if b.BudgetMoney != want {
		t.Fatalf("calcBudget() = %+v, want %+v", b.BudgetMoney, want)
	}

	b.deductBudget(1_500_000, &b.BudgetMoney.Fuel)

	if b.AccountBalance != 8_500_000 || b.BudgetMoney.Fuel != 6_500_000 || b.BudgetMoney.Maintenance != 4_000_000 {
		t.Fatalf("after deductBudget: balance %v, budgets %+v; want balance 8500000 and only fuel reduced to 6500000",
			b.AccountBalance, b.BudgetMoney)
	}
}
