package bot

import (
	"context"
	"fmt"
	"log/slog"
	"sort"
	"strings"

	"github.com/ashokhin/am4bot/internal/model"
	"github.com/ashokhin/am4bot/internal/utils"
	"github.com/chromedp/chromedp"
)

// maintenance performs maintenance operations on aircraft, including A-Checks, repairs, and modifications.
func (b *Bot) maintenance(ctx context.Context) error {
	slog.Info("aircraft maintenance")

	slog.Debug("open pop-up window", "window", "maintenance")
	// open the "Maintenance" pop-up
	if err := utils.DoClickElement(ctx, model.BUTTON_MAIN_MAINTENANCE); err != nil {
		return fmt.Errorf("maintenance: open maintenance window: %w", err)
	}

	defer utils.DoClickElement(ctx, model.BUTTON_COMMON_CLOSE_POPUP)

	// perform the 'A-Check' operation on all eligible aircraft
	if err := b.aCheckAllAircraft(ctx); err != nil {
		return fmt.Errorf("maintenance: aCheckAllAircraft: %w", err)
	}

	// perform the 'Repair' operation on all eligible aircraft
	if err := b.repairAllAircraft(ctx); err != nil {
		return fmt.Errorf("maintenance: repairAllAircraft: %w", err)
	}

	// perform the 'Modify' operation on all eligible aircraft
	if err := b.modifyAllAircraft(ctx); err != nil {
		return fmt.Errorf("maintenance: modifyAllAircraft: %w", err)
	}

	return nil
}

// aCheckAllAircraft performs A-Check maintenance on all eligible aircraft.
func (b *Bot) aCheckAllAircraft(ctx context.Context) error {
	var aircraftNeedACheck int

	slog.Info("search aircraft which need A-Check")
	slog.Debug("get list of aircraftElements")

	// open "Plan +" tab, then click on "Bulk A-Check" button
	if err := utils.OpenView(ctx, chromedp.WaitVisible(chromedp.CSS(model.LIST_MAINTENANCE_BULK_ACHECK_AC_LIST)),
		model.BUTTON_COMMON_TAB2, model.BUTTON_MAINTENANCE_BULK_ACHECK,
	); err != nil {
		return fmt.Errorf("aCheckAllAircraft: open bulk a-check: %w", err)
	}

	// search all "aircraft" rows
	aircraftElemList, err := utils.Run(ctx, chromedp.Nodes(chromedp.CSSAll(model.LIST_MAINTENANCE_BULK_ACHECK_AC_LIST)))
	if err != nil {
		return fmt.Errorf("aCheckAllAircraft: get aircraft list: %w", err)
	}

	// Select all eligible aircraft for A-Check maintenance and count total A-Check cost
	for _, aircraftElem := range aircraftElemList {
		var acACheckHours int

		if err := utils.Do(ctx,
			utils.GetIntFromChildElement(model.TEXT_MAINTENANCE_BULK_ACHECK_HOURS, &acACheckHours, aircraftElem),
		); err != nil {
			slog.Warn("error in Bot.aCheckAllAircraft > utils.GetIntFromChildElement", "error", err)

			continue
		}

		if acACheckHours > b.Conf.AircraftMaxHoursToCheck {
			slog.Debug("skip aircraft", "a-check hours", acACheckHours)

			continue
		}

		slog.Debug("add aircraft for a-check", "a-check hours", acACheckHours)

		if err := utils.Do(ctx,
			chromedp.Click(chromedp.CSS(model.TEXT_MAINTENANCE_BULK_ACHECK_HOURS), chromedp.FromNode(aircraftElem)),
		); err != nil {
			slog.Warn("error in Bot.aCheckAllAircraft > click 'Plan' button for aircraft", "error", err)

			continue
		}

		aircraftNeedACheck++
	}

	if aircraftNeedACheck == 0 {
		slog.Info("no aircraft need A-Check")

		return nil
	}

	// Get total A-Check cost for all selected aircraft
	var totalACheckCost float64

	if err := utils.Do(ctx,
		utils.GetFloatFromElement(model.TEXT_MAINTENANCE_BULK_ACHECK_COST, &totalACheckCost),
	); err != nil {
		return fmt.Errorf("aCheckAllAircraft: get total A-Check cost: %w", err)
	}

	slog.Info("found aircraft for a-check", "count", aircraftNeedACheck, "totalCost", int(totalACheckCost))

	if totalACheckCost > b.BudgetMoney.Maintenance {
		slog.Warn("total A-Check maintenance cost is too expensive", "cost", int(totalACheckCost),
			"budget", int(b.BudgetMoney.Maintenance), "operation", "a-check")

		return nil
	}

	slog.Info("plan A-Check maintenance for selected aircraft", "count", aircraftNeedACheck, "totalCost", int(totalACheckCost))

	// Click the "Plan bulk check" button to schedule A-Check maintenance for all selected aircraft
	if err := utils.Do(ctx,
		utils.ClickElement(model.BUTTON_MAINTENANCE_BULK_ACHECK_PLAN),
	); err != nil {
		return fmt.Errorf("aCheckAllAircraft: plan A-Check: %w", err)
	}

	// update budget and account balance
	b.deductBudget(totalACheckCost, &b.BudgetMoney.Maintenance)

	return nil
}

// repairAllAircraft performs repair maintenance on all eligible aircraft.
func (b *Bot) repairAllAircraft(ctx context.Context) error {
	slog.Info("search aircraft which need repair")
	slog.Debug("get list of aircraftElements")

	// open "Plan +" tab, then "Bulk Repair" menu
	if err := utils.OpenView(ctx, chromedp.WaitReady(chromedp.CSS(model.SELECT_MAINTENANCE_BULK_REPAIR_PERCENT)),
		model.BUTTON_COMMON_TAB2, model.BUTTON_MAINTENANCE_BULK_REPAIR,
	); err != nil {
		return fmt.Errorf("repairAllAircraft: open bulk repair: %w", err)
	}

	if err := utils.Do(ctx,
		// set "Repair %" filter
		chromedp.SetValue(chromedp.CSS(model.SELECT_MAINTENANCE_BULK_REPAIR_PERCENT), b.Conf.AircraftWearPercent),
	); err != nil {
		return fmt.Errorf("repairAllAircraft: set repair filter: %w", err)
	}

	// Check if repair cost is visible after setting the filter, if not - then no aircraft need repair
	if !utils.IsElementVisible(ctx, model.TEXT_MAINTENANCE_BULK_REPAIR_COST) {
		slog.Info("no aircraft need repair")

		return nil
	}

	var totalRepairCost float64

	if err := utils.Do(ctx,
		utils.GetFloatFromElement(model.TEXT_MAINTENANCE_BULK_REPAIR_COST, &totalRepairCost),
	); err != nil {
		return fmt.Errorf("repairAllAircraft: get total repair cost: %w", err)
	}

	slog.Info("found aircraft for repair", "totalCost", int(totalRepairCost))

	if totalRepairCost > b.BudgetMoney.Maintenance {
		slog.Warn("total repair maintenance cost is too expensive", "cost", int(totalRepairCost),
			"budget", int(b.BudgetMoney.Maintenance), "operation", "repair")

		return nil
	}

	slog.Info("plan repair maintenance for selected aircraft", "totalCost", int(totalRepairCost))

	if err := utils.Do(ctx,
		utils.ClickElement(model.BUTTON_MAINTENANCE_BULK_REPAIR_PLAN),
	); err != nil {
		return fmt.Errorf("repairAllAircraft: plan repair: %w", err)
	}

	// update budget and account balance
	b.deductBudget(totalRepairCost, &b.BudgetMoney.Maintenance)

	return nil
}

// modifyAllAircraft performs modification on the most recently registered eligible aircraft,
// limited by the configured AircraftModifyLimit.
func (b *Bot) modifyAllAircraft(ctx context.Context) error {
	var aircraftPlaned int
	var aircraftNeedModify []model.Aircraft

	slog.Info("search aircraft which need modify")
	slog.Debug("get list of aircraftElements")

	// open "Plan +" tab, then click on "Base only" button
	if err := utils.OpenView(ctx, chromedp.WaitReady(chromedp.CSS(model.VIEW_MAINTENANCE_AC_LIST)),
		model.BUTTON_COMMON_TAB2, model.BUTTON_MAINTENANCE_BASE_ONLY,
	); err != nil {
		return fmt.Errorf("modifyAllAircraft: open base-only view: %w", err)
	}

	// search all "aircraft" rows; none at all means that every aircraft is in flight
	aircraftElemList, err := utils.Run(ctx, chromedp.Nodes(chromedp.CSSAll(model.LIST_MAINTENANCE_AC_LIST), chromedp.AtLeast(0)))
	if err != nil {
		return fmt.Errorf("modifyAllAircraft: get aircraft list: %w", err)
	}

	// the "Maintenance list" element is dynamic, it means that we have to search
	// every aircraft individually by it's reg.number, inside the Bot.maintenanceAcByType function

	// create "aircraft" list
	for _, aircraftElem := range aircraftElemList {

		var aircraft model.Aircraft

		aircraft.RegNumber = aircraftElem.AttributeValue(model.TEXT_MAINTENANCE_AC_REG_NUMBER)
		aircraft.AcType = aircraftElem.AttributeValue(model.TEXT_MAINTENANCE_AC_TYPE)

		slog.Debug("add aircraft for modify check", "aircraft", aircraft.RegNumber)

		aircraftNeedModify = append(aircraftNeedModify, aircraft)
	}

	slog.Debug("sort and slice aircraft for modify list", "slice_limit", b.Conf.AircraftModifyLimit)

	// sort "aircraft" list by reg.number and get only last "Conf.AircraftModifyLimit" number of aircraft
	// Note: Sorting is lexicographical; registration numbers with mixed formats or without zero-padding may not sort numerically.
	// If numerical sorting is required, normalize RegNumber before sorting.
	sort.Slice(aircraftNeedModify, func(i, j int) bool {
		return aircraftNeedModify[i].RegNumber < aircraftNeedModify[j].RegNumber
	})

	if len(aircraftNeedModify) >= b.Conf.AircraftModifyLimit {
		aircraftNeedModify = aircraftNeedModify[len(aircraftNeedModify)-b.Conf.AircraftModifyLimit:]
	}

	slog.Debug("sorted and sliced aircraft for modify list", "list_length", len(aircraftNeedModify), "list", aircraftNeedModify)

	for _, aircraft := range aircraftNeedModify {
		slog.Debug("try to modify aircraft", "aircraft", aircraft.RegNumber)

		if mntOperationPerformed, err := b.modifyAc(ctx, aircraft); err != nil {
			return fmt.Errorf("modifyAllAircraft: modifyAc: %w", err)
		} else if mntOperationPerformed {
			aircraftPlaned++
		}
	}

	if aircraftPlaned > 0 {
		slog.Info("aircraft modify planed", "count", aircraftPlaned)
	} else {
		slog.Info("no aircraft need modification")
	}

	return nil
}

// modifyAc performs a specific maintenance operation (A-Check, Repair, Modify) on a given aircraft.
func (b *Bot) modifyAc(ctx context.Context, ac model.Aircraft) (bool, error) {
	var mntOperationCost float64

	slog.Debug("modify aircraft", "reg.number", strings.ToUpper(ac.RegNumber))
	slog.Debug("get cost for aircraft modification", "reg.number", strings.ToUpper(ac.RegNumber))

	// The row is addressed by its registration number, not by a node found
	// earlier: the game re-renders the list after the tab opens, and a click
	// on a replaced node never lands.
	acRow := fmt.Sprintf("%s[%s=%q]", model.LIST_MAINTENANCE_AC_LIST, model.TEXT_MAINTENANCE_AC_REG_NUMBER, ac.RegNumber)

	// open modification window
	if err := utils.OpenView(ctx, chromedp.WaitVisible(chromedp.CSS(model.CHECKBOX_MAINTENANCE_MODIFY_MOD1)),
		model.BUTTON_COMMON_TAB2, acRow+" "+model.BUTTON_MAINTENANCE_MODIFY,
	); err != nil {
		rows, rowsErr := utils.Run(ctx, chromedp.Nodes(chromedp.CSSAll(acRow), chromedp.AtLeast(0)))
		if rowsErr == nil && len(rows) == 0 {
			slog.Warn("aircraft row not found", "reg.number", strings.ToUpper(ac.RegNumber))

			return false, nil
		}

		return false, fmt.Errorf("modifyAc: open modification window: %w", err)
	}

	// select all available modification options
	if err := utils.Do(ctx,
		chromedp.Click(chromedp.CSS(model.CHECKBOX_MAINTENANCE_MODIFY_MOD1)),
		chromedp.Click(chromedp.CSS(model.CHECKBOX_MAINTENANCE_MODIFY_MOD2)),
		chromedp.Click(chromedp.CSS(model.CHECKBOX_MAINTENANCE_MODIFY_MOD3)),
	); err != nil {
		return false, fmt.Errorf("modifyAc: flag modify options: %w", err)
	}

	// get final cost for maintenance operation
	if err := utils.Do(ctx,
		utils.GetFloatFromElement(model.TEXT_MAINTENANCE_MODIFY_TOTAL_COST, &mntOperationCost),
	); err != nil {
		return false, fmt.Errorf("modifyAc: get operation cost: %w", err)
	}

	slog.Debug("modification cost", "cost", int(mntOperationCost), "reg.number", strings.ToUpper(ac.RegNumber))

	if mntOperationCost == 0 {
		slog.Debug("modification cost is $0")

		return false, nil
	}

	if mntOperationCost > b.BudgetMoney.Maintenance {
		slog.Warn("modification is too expensive", "cost", int(mntOperationCost),
			"budget", int(b.BudgetMoney.Maintenance), "operation", "modify",
			"reg.number", strings.ToUpper(ac.RegNumber))

		return false, nil
	}

	slog.Info("plan modification", "reg.number", strings.ToUpper(ac.RegNumber))

	if err := utils.Do(ctx,
		utils.ClickElement(model.BUTTON_MAINTENANCE_PLAN_MODIFY),
	); err != nil {
		return false, fmt.Errorf("modifyAc: plan modification: %w", err)
	}

	// update budget and account balance
	b.deductBudget(mntOperationCost, &b.BudgetMoney.Maintenance)

	return true, nil
}
