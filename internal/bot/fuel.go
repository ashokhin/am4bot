package bot

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/ashokhin/am4bot/internal/model"
	"github.com/ashokhin/am4bot/internal/utils"
	"github.com/chromedp/chromedp"
)

// FUEL_MINIMUM_AMOUNT defines the minimum amount of fuel that system allows to be purchased
const FUEL_MINIMUM_AMOUNT float64 = 1000.00

// fuel is checking fuel levels and buying them if price is good
// or levels are critical
func (b *Bot) fuel(ctx context.Context) error {
	slog.Info("check fuel")

	fuelList := []model.Fuel{
		{
			FuelType: "fuel",
		},
		{
			FuelType: "co2",
		},
	}

	// open fuel window
	if err := utils.OpenPopup(ctx, model.BUTTON_MAIN_FUEL, model.BUTTON_COMMON_TAB1); err != nil {
		return fmt.Errorf("fuel: open fuel window: %w", err)
	}

	defer utils.ClosePopup(ctx)

	// iterate over fuel types
	for _, fuelEntry := range fuelList {
		slog.Debug("processing fuel type", "type", fuelEntry.FuelType)

		if err := b.checkFuelType(ctx, &fuelEntry); err != nil {
			return fmt.Errorf("fuel: checkFuelType %s: %w", fuelEntry.FuelType, err)
		}

		slog.Debug("fuel collected", "type", fuelEntry.FuelType, "fuel", fuelEntry)

		// skip full fuel type if already full
		if fuelEntry.IsFull {
			slog.Debug("fuel is full", "type", fuelEntry.FuelType)

			continue
		}

		// try to buy fuel
		if err := b.buyFuelType(ctx, &fuelEntry); err != nil {
			return fmt.Errorf("fuel: buyFuelType %s: %w", fuelEntry.FuelType, err)
		}
	}

	return nil
}

// selectFuelTab clicks the appropriate fuel type tab. Its error matters: both
// tabs share the same price and amount elements, so carrying on would read and
// buy the other fuel type.
func (b *Bot) selectFuelTab(ctx context.Context, fuelType string) error {
	switch fuelType {
	case "fuel":
		return utils.DoClickElement(ctx, model.BUTTON_COMMON_TAB1)
	case "co2":
		// the pop-up opens with the other tab, so a lost click must not pass
		return utils.SwitchView(ctx, model.BUTTON_COMMON_TAB2, model.VIEW_FUEL_CO2)
	default:
		return fmt.Errorf("unknown fuel type %q", fuelType)
	}
}

// checkFuelType retrieves fuel information for a specific fuel type
func (b *Bot) checkFuelType(ctx context.Context, fuelStruct *model.Fuel) error {
	slog.Debug("check fuel type", "type", fuelStruct.FuelType)

	if err := b.selectFuelTab(ctx, fuelStruct.FuelType); err != nil {
		return fmt.Errorf("select %s tab: %w", fuelStruct.FuelType, err)
	}

	// retrieve fuel information
	if err := utils.Do(ctx,
		utils.GetFloatFromElement(model.TEXT_FUEL_FUEL_PRICE, &fuelStruct.Price),
		utils.GetFloatFromElement(model.TEXT_FUEL_FUEL_HOLDING, &fuelStruct.Holding),
		utils.GetFloatFromElement(model.TEXT_FUEL_FUEL_CAPACITY, &fuelStruct.Capacity),
	); err != nil {
		return fmt.Errorf("checkFuelType %s: %w", fuelStruct.FuelType, err)
	}

	slog.Debug("set prometheus metrics", "type", fuelStruct.FuelType, "fuel", *fuelStruct)

	b.PrometheusMetrics.FuelHolding.WithLabelValues(fuelStruct.FuelType).Set(fuelStruct.Holding)
	b.PrometheusMetrics.FuelLimit.WithLabelValues(fuelStruct.FuelType).Set(fuelStruct.Capacity)
	b.PrometheusMetrics.FuelPrice.WithLabelValues(fuelStruct.FuelType).Set(fuelStruct.Price)

	// Set IsFull using helper for clarity.
	fuelStruct.IsFull = isFuelFull(fuelStruct.Capacity, fuelStruct.Holding)

	return nil
}

// isFuelFull determines if the fuel tank is considered full based on the minimum amount threshold.
func isFuelFull(capacity, holding float64) bool {
	needAmount := capacity - holding
	return needAmount < FUEL_MINIMUM_AMOUNT
}

// buyFuelType attempts to purchase fuel of a specific type based on budget and price conditions
func (b *Bot) buyFuelType(ctx context.Context, fuelStruct *model.Fuel) error {
	var fuelExpectedPrice float64

	slog.Debug("buy fuel type", "type", fuelStruct.FuelType)

	// select fuel tab depending on fuel type and set expected price
	switch fuelStruct.FuelType {
	case "fuel":
		fuelExpectedPrice = b.Conf.FuelPrice.Fuel
	case "co2":
		fuelExpectedPrice = b.Conf.FuelPrice.Co2
	}

	plan := planFuelPurchase(*fuelStruct, fuelExpectedPrice, b.Conf.FuelCriticalPercent, b.BudgetMoney.Fuel)

	switch plan.reason {
	case fuelBuyCritical:
		slog.Info("not enough fuel (less than fuel_critical_percent)", "type", fuelStruct.FuelType,
			"keepPercent", int(plan.keepPercent),
			"critical_percent", int(b.Conf.FuelCriticalPercent))
	case fuelSkipTooExpensive:
		slog.Info("fuel is too expensive", "type", fuelStruct.FuelType, "price", int(fuelStruct.Price),
			"expected", int(fuelExpectedPrice))

		return nil
	case fuelSkipOverBudget:
		slog.Info("not enough money for buying fuel", "type", fuelStruct.FuelType, "need", int(plan.cost),
			"budget", int(b.BudgetMoney.Fuel))

		return nil
	}

	fuelNeedAmount, amountPrice := plan.amount, plan.cost

	// define fuel amount string for input field
	fuelNeedAmountString := fmt.Sprintf("%d", int(fuelNeedAmount))

	slog.Debug("buying fuel", "type", fuelStruct.FuelType, "amount", fuelNeedAmountString, "price", int(amountPrice))

	// perform buy fuel action
	if err := utils.Do(ctx,
		chromedp.SendKeys(chromedp.CSS(model.TEXT_FIELD_FUEL_AMOUNT), fuelNeedAmountString),
		utils.ClickElement(model.BUTTON_FUEL_BUY),
	); err != nil {
		return fmt.Errorf("buyFuelType %s: %w", fuelStruct.FuelType, err)
	}

	slog.Debug("money before", "AccountBalance", int(b.AccountBalance), "fuelBudget", int(b.BudgetMoney.Fuel))
	// update bot money values after purchase
	b.deductBudget(amountPrice, &b.BudgetMoney.Fuel)
	slog.Debug("money after", "AccountBalance", int(b.AccountBalance), "fuelBudget", int(b.BudgetMoney.Fuel))

	return nil
}

// fuelPlanReason is why planFuelPurchase bought or skipped.
type fuelPlanReason int

const (
	// fuelBuyGoodPrice buys because the price is at or below the
	// configured good price and the purchase fits the fuel budget.
	fuelBuyGoodPrice fuelPlanReason = iota
	// fuelBuyCritical buys regardless of price and budget because the
	// tank is at or below fuel_critical_percent: running dry grounds
	// every flight, which costs more than expensive fuel.
	fuelBuyCritical
	// fuelSkipTooExpensive skips because the price is above the good price.
	fuelSkipTooExpensive
	// fuelSkipOverBudget skips because filling up would exceed the budget.
	fuelSkipOverBudget
)

// fuelPlan is planFuelPurchase's decision for one fuel type.
type fuelPlan struct {
	// amount is how much to buy: enough to fill the tank.
	amount float64
	// cost is what amount costs; the game prices fuel per 1000 units.
	cost float64
	// keepPercent is how full the tank is now, in percent.
	keepPercent float64
	reason      fuelPlanReason
}

// planFuelPurchase decides whether to fill the tank described by f, given
// the configured good price, the critical fill level in percent and the
// remaining fuel budget. A critically low tank is filled at any price;
// otherwise the price must be good and the cost must fit the budget.
func planFuelPurchase(f model.Fuel, goodPrice, criticalPercent, budget float64) fuelPlan {
	plan := fuelPlan{amount: f.Capacity - f.Holding}
	plan.cost = plan.amount * f.Price / 1000

	if f.Capacity > 0 {
		plan.keepPercent = f.Holding / f.Capacity * 100
	}

	switch {
	case plan.keepPercent <= criticalPercent:
		plan.reason = fuelBuyCritical
	case f.Price > goodPrice:
		plan.reason = fuelSkipTooExpensive
	case plan.cost > budget:
		plan.reason = fuelSkipOverBudget
	default:
		plan.reason = fuelBuyGoodPrice
	}

	return plan
}
