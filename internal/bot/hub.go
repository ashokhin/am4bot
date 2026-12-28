package bot

import (
	"context"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"time"

	"github.com/ashokhin/am4bot/internal/model"
	"github.com/ashokhin/am4bot/internal/utils"

	"github.com/chromedp/chromedp"
)

const (
	// HUB_WEAR_PERCENT_FOR_REPAIR defines the wear percentage threshold for lounge repair
	HUB_WEAR_PERCENT_FOR_REPAIR float64 = 16.0
)

// hubs checks the status of all hubs, collects statistics, repairs lounges if needed, and buys catering.
func (b *Bot) hubs(ctx context.Context) error {
	var globalNeedRepair bool
	var err error

	slog.Info("check hubs")

	// check Alert icon for lounge on the "Flight Info" menu
	globalNeedRepair = utils.IsElementVisible(ctx, model.ICON_FI_LOUNGE_ALERT)

	slog.Debug("repair status", "need_repair", globalNeedRepair)
	slog.Debug("open pop-up window", "window", "hubs")

	// open hubs window
	if err = utils.OpenPopup(ctx, model.BUTTON_MAIN_HUBS, model.LIST_HUBS_HUBS); err != nil {
		return fmt.Errorf("hubs: open hubs: %w", err)
	}

	defer utils.ClosePopup(ctx)

	slog.Debug("get list of hubs webElements")

	// get list of Hubs
	hubsElemList, err := utils.Run(ctx, chromedp.Nodes(chromedp.CSSAll(model.LIST_HUBS_HUBS)))
	if err != nil {
		return fmt.Errorf("hubs: get hubs list: %w", err)
	}

	var hubsMap map[string]model.Hub
	// collect metrics for all hubs
	if hubsMap, err = b.hubsCollectMetrics(ctx, hubsElemList); err != nil {
		return fmt.Errorf("hubs: hubsCollectMetrics: %w", err)
	}

	// repair lounges if needed
	if globalNeedRepair && b.Conf.RepairLounges {
		if err := b.hubsLoungesRepair(ctx, hubsMap); err != nil {
			return fmt.Errorf("hubs: hubsLoungesRepair: %w", err)
		}
	}

	// buy catering
	if b.Conf.BuyCateringIfMissing {
		slog.Debug("buy catering for hubs which miss it")

		if err := b.hubsBuyCatering(ctx, hubsMap); err != nil {
			return fmt.Errorf("hubs: hubsBuyCatering: %w", err)
		}
	}

	return nil
}

// sortedHubNames returns the hub names from the map sorted alphabetically,
// so that limited operations (repair, catering) pick the same hubs on every run.
func sortedHubNames(hubsMap map[string]model.Hub) []string {
	names := make([]string, 0, len(hubsMap))
	for name := range hubsMap {
		names = append(names, name)
	}

	sort.Strings(names)

	return names
}

// hubsCollectMetrics collects Prometheus metrics for all available hubs
func (b *Bot) hubsCollectMetrics(ctx context.Context, hubsElemList []*chromedp.Node) (map[string]model.Hub, error) {
	hubsMap := make(map[string]model.Hub)
	// get metrics for all hubs in hubsElemList
	for _, hubElem := range hubsElemList {
		var hub model.Hub

		hub.HubCdpNode = hubElem

		slog.Debug("hubElem", "elem", hub.HubCdpNode)

		// retrieve hub statistics
		hubName, err := utils.Run(ctx, chromedp.Text(chromedp.CSS(model.TEXT_HUBS_HUB_NAME), chromedp.FromNode(hub.HubCdpNode)))
		if err == nil {
			err = utils.Do(ctx,
				utils.GetFloatFromChildElement(model.TEXT_HUBS_HUB_DEPARTURES, &hub.Departures, hub.HubCdpNode),
				utils.GetFloatFromChildElement(model.TEXT_HUBS_HUB_ARRIVALS, &hub.Arrivals, hub.HubCdpNode),
				utils.GetFloatFromChildElement(model.TEXT_HUBS_HUB_PAX_DEPARTED, &hub.PaxDeparted, hub.HubCdpNode),
				utils.GetFloatFromChildElement(model.TEXT_HUBS_HUB_PAX_ARRIVED, &hub.PaxArrived, hub.HubCdpNode),
			)
		}

		if err != nil {
			return nil, fmt.Errorf("hubsCollectMetrics: get hub info: %w", err)
		}

		// check if catering is present
		hub.HasCatering = utils.IsSubElementVisible(ctx, model.ICON_HUBS_CATERING, hub.HubCdpNode)

		b.PrometheusMetrics.HubStatsTotal.WithLabelValues(hubName, "departures").Set(hub.Departures)
		b.PrometheusMetrics.HubStatsTotal.WithLabelValues(hubName, "arrivals").Set(hub.Arrivals)
		b.PrometheusMetrics.HubStatsTotal.WithLabelValues(hubName, "paxDeparted").Set(hub.PaxDeparted)
		b.PrometheusMetrics.HubStatsTotal.WithLabelValues(hubName, "paxArrived").Set(hub.PaxArrived)

		hubsMap[hubName] = hub
	}

	return hubsMap, nil
}

// hubsLoungesRepair performs repair operation for limited number of hubs. Limit comes from the
// configuration option "bot.Conf.hubs_maintenance_limit"
func (b *Bot) hubsLoungesRepair(ctx context.Context, hubsMap map[string]model.Hub) error {
	var err error
	loungesRepairCount := 0

	// open lounges maintenance tab
	if err = utils.SwitchView(ctx, model.BUTTON_HUBS_LOUNGES_MAINTENANCE, model.LIST_HUBS_LOUNGES); err != nil {
		return fmt.Errorf("hubsLoungesRepair: open lounges maintenance tab: %w", err)
	}

	// perform repair for the first N ( defined by the config option "bot.Conf.hubs_maintenance_limit")
	// hubs number in hubsMap. Iterate over sorted hub names for deterministic selection,
	// because Go map iteration order is randomized.
	for _, hubName := range sortedHubNames(hubsMap) {
		hub := hubsMap[hubName]

		if loungesRepairCount >= b.Conf.HubsMaintenanceLimit {
			slog.Info("Maximum lounges limit for repair has been reached for this run", "hubs_maintenance_limit", b.Conf.HubsMaintenanceLimit)

			break
		}

		// collect lounges info and update hub object by reference
		if err = b.collectLoungeInfo(ctx, hubName, &hub); err != nil {
			return fmt.Errorf("hubsLoungesRepair: collectLoungeInfo: %w", err)
		}

		// update hub info in hubsMap
		hubsMap[hubName] = hub

		// skip hubs which do not need repair
		if !hub.NeedsRepair {
			slog.Debug("lounge doesn't need repair", "hub", hubName)

			continue
		}

		slog.Info("repair lounge", "hub", hubName)

		if err := b.repairLounge(ctx, &hub); err != nil {
			return fmt.Errorf("hubsLoungesRepair: repairLounge: %w", err)
		}

		loungesRepairCount++
	}

	slog.Debug("go back to the 'hubs' window")

	if err = utils.SwitchView(ctx, model.BUTTON_HUBS_LOUNGES_BACK_TO_HUBS, model.LIST_HUBS_HUBS); err != nil {
		return fmt.Errorf("hubsLoungesRepair: go back to hubs: %w", err)
	}

	return nil
}

// collectLoungeInfo collects information about hub's lounge and overrides the hub object by reference
func (b *Bot) collectLoungeInfo(ctx context.Context, hubName string, hub *model.Hub) error {
	// open lounges tab and get list of lounges
	loungesElemList, err := utils.Run(ctx, chromedp.Nodes(chromedp.CSSAll(model.LIST_HUBS_LOUNGES)))
	if err != nil {
		return fmt.Errorf("collectLoungeInfo: get lounges list: %w", err)
	}

	// enrich lounges info into hubsMap
	for _, loungeElem := range loungesElemList {
		var loungeWearPercent float64
		var needsRepair bool

		// retrieve lounge statistics
		loungeName, err := utils.Run(ctx, chromedp.Text(chromedp.CSS(model.TEXT_HUBS_LOUNGES_LOUNGE_NAME), chromedp.FromNode(loungeElem)))
		if err == nil {
			err = utils.Do(ctx, utils.GetFloatFromChildElement(model.TEXT_HUBS_LOUNGES_LOUNGE_WEAR_PERCENT, &loungeWearPercent, loungeElem))
		}

		if err != nil {
			return fmt.Errorf("collectLoungeInfo: get lounge info: %w", err)
		}

		// standardize lounge name to upper case for further comparison
		loungeName = strings.ToUpper(loungeName)

		slog.Debug("lounge name", "name", loungeName)
		slog.Debug("lounge wear percent", "wear_percent", loungeWearPercent)

		// check if lounge needs repair
		if loungeWearPercent >= HUB_WEAR_PERCENT_FOR_REPAIR {
			needsRepair = true
		} else {
			needsRepair = false
		}

		slog.Debug("lounge needs repair", "needs_repair", needsRepair)

		// set lounge wear percent and repair status into hubsMap
		if strings.Contains(hubName, loungeName) {
			hub.NeedsRepair = needsRepair
			hub.LoungeCdpNode = loungeElem

			slog.Debug("updated hub info in hubsMap", "hub_name", hubName, "hub_info", hub)

			return nil
		}
	}

	return nil
}

// hubsBuyCatering buys catering for limited number of hubs. Limit comes from the
// configuration option "bot.Conf.hubs_maintenance_limit"
func (b *Bot) hubsBuyCatering(ctx context.Context, hubsMap map[string]model.Hub) error {
	hubsBuyCateringCount := 0
	// perform catering buy for the first N ( defined by the config option "bot.Conf.hubs_maintenance_limit")
	// hubs number in hubsMap. Iterate over sorted hub names for deterministic selection.
	for _, hubName := range sortedHubNames(hubsMap) {
		hub := hubsMap[hubName]

		if hubsBuyCateringCount >= b.Conf.HubsMaintenanceLimit {
			slog.Info("Maximum hubs limit for catering has been reached for this run", "hubs_maintenance_limit", b.Conf.HubsMaintenanceLimit)

			break
		}

		// buy catering if not present
		if !hub.HasCatering {
			slog.Info("buy catering for hub", "hub", hubName)

			if err := b.buyCatering(ctx, hubName); err != nil {
				return fmt.Errorf("hubsBuyCatering: buyCatering: %w", err)
			}

			hubsBuyCateringCount++
		}
	}

	return nil
}

// repairLounge repairs the lounge of a specific hub if the repair cost is within the maintenance budget.
func (b *Bot) repairLounge(ctx context.Context, hub *model.Hub) error {
	slog.Debug("repair lounge function")

	var loungeRepairCost float64

	if utils.IsSubElementVisible(ctx, model.TEXT_HUBS_LOUNGES_LOUNGE_REPAIR_COST, hub.LoungeCdpNode) {
		// get repair cost
		if err := utils.Do(ctx,
			utils.GetFloatFromChildElement(model.TEXT_HUBS_LOUNGES_LOUNGE_REPAIR_COST, &loungeRepairCost, hub.LoungeCdpNode),
		); err != nil {
			return fmt.Errorf("repairLounge: get lounge repair cost: %w", err)
		}
	} else {
		slog.Debug("lounge repair cost element isn't visible, set repair cost to 0.0")

		return nil
	}

	slog.Debug("repair cost", "value", int(loungeRepairCost))

	slog.Debug("available money", "value", int(b.BudgetMoney.Maintenance))

	if loungeRepairCost > b.BudgetMoney.Maintenance {
		slog.Warn("lounge repair is too expensive", "cost", int(loungeRepairCost),
			"budget", int(b.BudgetMoney.Maintenance))

		return nil
	}

	slog.Info("repair lounge", "repairCost", int(loungeRepairCost),
		"BudgetMoney.Maintenance", int(b.BudgetMoney.Maintenance))

	if err := utils.Do(ctx,
		chromedp.Click(chromedp.CSS(model.BUTTON_HUBS_LOUNGES_LOUNGE_REPAIR), chromedp.FromNode(hub.LoungeCdpNode)),
		// leave the game time to handle the order before the next click
		chromedp.Sleep(2*time.Second),
	); err != nil {
		return fmt.Errorf("repairLounge: click repair: %w", err)
	}

	// reduce current account money and maintenance budget by repair cost
	b.deductBudget(loungeRepairCost, &b.BudgetMoney.Maintenance)

	// after clicking the "repair" button,
	// lounges grid is redrawn, so we need to re-open lounges maintenance tab
	if err := utils.SwitchView(ctx, model.BUTTON_HUBS_LOUNGES_BACK_TO_HUBS, model.LIST_HUBS_HUBS); err != nil {
		return fmt.Errorf("repairLounge: go back to hubs: %w", err)
	}

	if err := utils.SwitchView(ctx, model.BUTTON_HUBS_LOUNGES_MAINTENANCE, model.LIST_HUBS_LOUNGES); err != nil {
		return fmt.Errorf("repairLounge: reopen lounges tab: %w", err)
	}

	return nil
}

// findHub returns the hub's row in the hub list as it is now. The game renders
// the list anew after a visit to the lounges tab, and a click on a row found
// before that never lands.
func findHub(ctx context.Context, hubName string) (*chromedp.Node, error) {
	hubsElemList, err := utils.Run(ctx, chromedp.Nodes(chromedp.CSSAll(model.LIST_HUBS_HUBS)))
	if err != nil {
		return nil, fmt.Errorf("get hubs list: %w", err)
	}

	for _, hubElem := range hubsElemList {
		name, err := utils.Run(ctx, chromedp.Text(chromedp.CSS(model.TEXT_HUBS_HUB_NAME), chromedp.FromNode(hubElem)))
		if err != nil {
			return nil, fmt.Errorf("get hub name: %w", err)
		}

		if name == hubName {
			return hubElem, nil
		}
	}

	return nil, fmt.Errorf("hub %q is not in the list", hubName)
}

// buyCatering buys catering for a specific hub if the catering cost is within the maintenance budget.
func (b *Bot) buyCatering(ctx context.Context, hubName string) error {
	slog.Debug("Buy catering function")

	hubNode, err := findHub(ctx, hubName)
	if err != nil {
		return fmt.Errorf("buyCatering: %w", err)
	}

	if err := utils.Do(ctx,
		chromedp.Click(chromedp.CSS(model.ELEMENT_HUB), chromedp.FromNode(hubNode)),
	); err != nil {
		return fmt.Errorf("buyCatering: select hub: %w", err)
	}

	// return to list of hubs when exiting from function
	defer utils.DoClickElement(ctx, model.BUTTON_HUBS_HUB_MANAGE_BACK)

	if !utils.IsElementVisible(ctx, model.BUTTON_HUBS_ADD_CATERING) {
		slog.Warn("button '+ Add catering' isn't visible")

		return nil
	}

	if err := utils.SwitchView(ctx, model.BUTTON_HUBS_ADD_CATERING, model.ELEM_HUBS_CATERING_OPTION_3); err != nil {
		return fmt.Errorf("buyCatering: open catering options: %w", err)
	}

	var cateringCost float64

	if err := utils.Do(ctx,
		utils.ClickElement(model.ELEM_HUBS_CATERING_OPTION_3),
		chromedp.SetValue(chromedp.CSS(model.SELECT_HUBS_CATERING_DURATION), b.Conf.CateringDurationHours),
		chromedp.SetValue(chromedp.CSS(model.SELECT_HUBS_CATERING_AMOUNT), b.Conf.CateringAmountOption),
		utils.GetFloatFromElement(model.TEXT_HUBS_CATERING_COST, &cateringCost),
	); err != nil {
		return fmt.Errorf("buyCatering: get catering cost: %w", err)
	}

	if cateringCost > b.BudgetMoney.Maintenance {
		slog.Warn("catering is too expensive", "cost", int(cateringCost),
			"budget", int(b.BudgetMoney.Maintenance))

		return nil
	}

	// buy catering
	if err := utils.Do(ctx,
		utils.ClickElement(model.BUTTON_HUBS_CATERING_BUY),
	); err != nil {
		return fmt.Errorf("buyCatering: buy catering: %w", err)
	}

	// reduce current account money and maintenance budget by catering cost
	b.deductBudget(cateringCost, &b.BudgetMoney.Maintenance)

	return nil
}
