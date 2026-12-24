package bot

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"strings"

	"github.com/ashokhin/am4bot/internal/model"
	"github.com/ashokhin/am4bot/internal/utils"
	"github.com/chromedp/cdproto/target"
	"github.com/chromedp/chromedp"
)

// companyStats retrieves and updates various statistics about the company.
func (b *Bot) companyStats(ctx context.Context) error {
	var (
		airlineReputation             float64
		cargoReputation               float64
		fleetSize                     float64
		acInflight                    float64
		acPendingMaintenance          float64
		acPendingDelivery             float64
		routes                        float64
		hubs                          float64
		hangarCapacity                float64
		sharePrice                    float64
		flightsOperated               float64
		passengersEconomyTransported  float64
		passengersBusinessTransported float64
		passengersFirstTransported    float64
		cargoTransportedLarge         float64
		cargoTransportedHeavy         float64
	)

	slog.Info("check company stats")
	slog.Debug("open pop-up window", "window", "overview")

	if err := utils.OpenPopup(ctx, model.BUTTON_FI_OVERVIEW, model.TEXT_OVERVIEW_AIRLINE_REPUTATION); err != nil {
		return fmt.Errorf("companyStats: open overview window: %w", err)
	}

	defer utils.ClosePopup(ctx)

	if err := utils.Do(ctx,
		utils.GetFloatFromElement(model.TEXT_OVERVIEW_AIRLINE_REPUTATION, &airlineReputation),
		utils.GetFloatFromElement(model.TEXT_OVERVIEW_CARGO_REPUTATION, &cargoReputation),
		utils.GetFloatFromElement(model.TEXT_OVERVIEW_FLEET_SIZE, &fleetSize),
		utils.GetFloatFromElement(model.TEXT_OVERVIEW_AC_PENDING_DELIVERY, &acPendingDelivery),
		utils.GetFloatFromElement(model.TEXT_OVERVIEW_ROUTES, &routes),
		utils.GetFloatFromElement(model.TEXT_OVERVIEW_HUBS, &hubs),
		utils.GetFloatFromElement(model.TEXT_OVERVIEW_AC_PENDING_MAINTENANCE, &acPendingMaintenance),
		utils.GetFloatFromElement(model.TEXT_OVERVIEW_HANGAR_CAPACITY, &hangarCapacity),
		utils.GetFloatFromElement(model.TEXT_OVERVIEW_AC_INFLIGHT, &acInflight),
		utils.GetFloatFromElement(model.TEXT_OVERVIEW_SHARE_PRICE, &sharePrice),
		utils.GetFloatFromElement(model.TEXT_OVERVIEW_FLIGHTS_OPERATED, &flightsOperated),
		utils.GetFloatFromElement(model.TEXT_OVERVIEW_PASSENGERS_ECONOMY_TRANSPORTED, &passengersEconomyTransported),
		utils.GetFloatFromElement(model.TEXT_OVERVIEW_PASSENGERS_BUSINESS_TRANSPORTED, &passengersBusinessTransported),
		utils.GetFloatFromElement(model.TEXT_OVERVIEW_PASSENGERS_FIRST_TRANSPORTED, &passengersFirstTransported),
		utils.GetFloatFromElement(model.TEXT_OVERVIEW_CARGO_TRANSPORTED_LARGE, &cargoTransportedLarge),
		utils.GetFloatFromElement(model.TEXT_OVERVIEW_CARGO_TRANSPORTED_HEAVY, &cargoTransportedHeavy),
	); err != nil {
		slog.Debug("error in Bot.companyStats", "error", err)

		return err
	}

	acWithoutRoute := (fleetSize - (acPendingDelivery + routes))

	utils.SetPromGaugeNonNeg(b.PrometheusMetrics.CompanyReputation.WithLabelValues("airline"), airlineReputation)
	utils.SetPromGaugeNonNeg(b.PrometheusMetrics.CompanyReputation.WithLabelValues("cargo"), cargoReputation)
	utils.SetPromGaugeNonNeg(b.PrometheusMetrics.CompanyFleetSize, fleetSize)
	utils.SetPromGaugeNonNeg(b.PrometheusMetrics.AircraftStatus.WithLabelValues("in_flight"), acInflight)
	utils.SetPromGaugeNonNeg(b.PrometheusMetrics.AircraftStatus.WithLabelValues("pending_delivery"), acPendingDelivery)
	utils.SetPromGaugeNonNeg(b.PrometheusMetrics.AircraftStatus.WithLabelValues("pending_maintenance"), acPendingMaintenance)
	utils.SetPromGaugeNonNeg(b.PrometheusMetrics.AircraftStatus.WithLabelValues("wo_route"), acWithoutRoute)
	utils.SetPromGaugeNonNeg(b.PrometheusMetrics.AircraftRoutesNumber, routes)
	utils.SetPromGaugeNonNeg(b.PrometheusMetrics.HubsNumber, hubs)
	utils.SetPromGaugeNonNeg(b.PrometheusMetrics.HangarCapacity, hangarCapacity)
	utils.SetPromGaugeNonNeg(b.PrometheusMetrics.SharePrice, sharePrice)
	utils.SetPromGaugeNonNeg(b.PrometheusMetrics.FlightsOperatedTotal, flightsOperated)
	utils.SetPromGaugeNonNeg(b.PrometheusMetrics.PassengersTransportedTotal.WithLabelValues("economy"), passengersEconomyTransported)
	utils.SetPromGaugeNonNeg(b.PrometheusMetrics.PassengersTransportedTotal.WithLabelValues("business"), passengersBusinessTransported)
	utils.SetPromGaugeNonNeg(b.PrometheusMetrics.PassengersTransportedTotal.WithLabelValues("first"), passengersFirstTransported)
	utils.SetPromGaugeNonNeg(b.PrometheusMetrics.CargoTransportedTotal.WithLabelValues("large"), cargoTransportedLarge)
	utils.SetPromGaugeNonNeg(b.PrometheusMetrics.CargoTransportedTotal.WithLabelValues("heavy"), cargoTransportedHeavy)

	return nil
}

// allianceStats retrieves and updates various statistics about the alliance.
func (b *Bot) allianceStats(ctx context.Context) error {
	var (
		contributedTotal  float64
		contributedPerDay float64
		allianceFlights   float64
		seasonMoney       float64
	)

	slog.Info("check alliance stats")
	alliancesMembersMap := make(map[string]model.AllianceMember)

	// if specific alliance IDs are provided in the configuration - collect stats for each alliance and its members and set them to Prometheus metrics
	if len(b.Conf.AllianceIDs) > 0 {
		for _, allianceID := range b.Conf.AllianceIDs {
			allianceMembersMapByID, err := b.allianceStatsByID(ctx, allianceID)
			if err != nil {
				slog.Warn("error in Bot.allianceStats > Bot.allianceStatsByID", "allianceID", allianceID, "error", err)
			}

			maps.Copy(alliancesMembersMap, allianceMembersMapByID)
		}

		// set Prometheus metrics for alliance members if specific alliance IDs are provided in the configuration
		b.setAllianceStats(alliancesMembersMap)
	}

	// collect and set Prometheus metrics for personal alliance overview stats (total contributed, contributed per day, flights, season money)
	slog.Debug("open pop-up window", "window", "alliance_overview")

	// a player without an alliance gets a pop-up with something else in it
	if err := utils.OpenPopup(ctx, model.BUTTON_ALLIANCE_INFO, ""); err != nil {
		return fmt.Errorf("allianceStats: open alliance window: %w", err)
	}

	defer utils.ClosePopup(ctx)

	if !utils.IsElementVisible(ctx, model.TEXT_ALLIANCE_CONTRIBUTED_TOTAL) {
		slog.Warn("no alliance stats available")

		return nil
	}

	if err := utils.Do(ctx,
		utils.GetFloatFromElement(model.TEXT_ALLIANCE_CONTRIBUTED_TOTAL, &contributedTotal),
		utils.GetFloatFromElement(model.TEXT_ALLIANCE_CONTRIBUTED_PER_DAY, &contributedPerDay),
		utils.GetFloatFromElement(model.TEXT_ALLIANCE_FLIGHTS, &allianceFlights),
		utils.GetFloatFromElement(model.TEXT_ALLIANCE_SEASON_MONEY, &seasonMoney),
	); err != nil {
		slog.Debug("error in Bot.allianceStats", "error", err)

		return err
	}

	utils.SetPromGaugeNonNeg(b.PrometheusMetrics.AllianceContributedTotal, contributedTotal)
	utils.SetPromGaugeNonNeg(b.PrometheusMetrics.AllianceContributedPerDay, contributedPerDay)
	utils.SetPromGaugeNonNeg(b.PrometheusMetrics.AllianceFlightsTotal, allianceFlights)
	utils.SetPromGaugeNonNeg(b.PrometheusMetrics.AllianceSeasonMoney, seasonMoney)

	return nil
}

func (b *Bot) allianceStatsByID(ctx context.Context, allianceID string) (map[string]model.AllianceMember, error) {
	var err error

	alStatsCtx, cancel := chromedp.NewContext(ctx)
	defer cancel()

	// No failure here fails the service, and a member without a share price
	// is an everyday one, so there is nothing to take a snapshot of.
	alStatsCtx = utils.OnFailure(alStatsCtx, func(error) {})

	slog.Debug("check alliance stats by id", "allianceID", allianceID)

	pageURL := fmt.Sprintf("%salliance_detail.php?id=%s", b.Conf.Url, allianceID)

	slog.Debug("navigate to alliance page", "url", pageURL)

	if err = chromedp.Do(alStatsCtx,
		chromedp.Navigate(pageURL),
	); err != nil {
		return nil, fmt.Errorf("allianceStatsByID %s: navigate: %w", allianceID, err)
	}

	// activate alliance page target because it opens in a new tab
	c := chromedp.FromContext(alStatsCtx)

	slog.Debug("activate alliance page target", "allianceID", allianceID)

	if _, err = chromedp.Call(alStatsCtx, target.ActivateTarget, target.ActivateTargetParams{TargetID: c.Target.TargetID}); err != nil {
		return nil, fmt.Errorf("allianceStatsByID %s: activate target: %w", allianceID, err)
	}

	// collect stats for all alliance members
	allianceMembersMap, err := b.wholeAllianceStats(alStatsCtx, allianceID)
	if err != nil {
		slog.Debug("error in Bot.allianceStatsByID > Bot.wholeAllianceStats", "allianceID", allianceID, "error", err)

		return nil, err
	}

	return allianceMembersMap, nil
}

// wholeAllianceStats collects statistics about all alliance members
func (b *Bot) wholeAllianceStats(ctx context.Context, allianceID string) (map[string]model.AllianceMember, error) {
	allianceName, err := utils.Run(ctx, chromedp.Text(chromedp.CSS(model.TEXT_ALLIANCE_PG_DETAIL_NAME)))
	if err != nil {
		return nil, fmt.Errorf("wholeAllianceStats %s: get alliance name: %w", allianceID, err)
	}

	slog.Debug("check whole alliance stats", "allianceID", allianceID, "allianceName", allianceName)

	slog.Debug("get list of all alliance members", "allianceID", allianceID, "allianceName", allianceName)

	// get list of all alliance members
	allianceMembersElemList, err := utils.Run(ctx, chromedp.Nodes(chromedp.CSSAll(model.LIST_ALLIANCE_MEMBERS)))
	if err != nil {
		return nil, fmt.Errorf("wholeAllianceStats %s: get members list: %w", allianceID, err)
	}

	allianceMembersMap := make(map[string]model.AllianceMember)

	for _, memberElem := range allianceMembersElemList {
		var (
			allianceMember model.AllianceMember
			uid            string
		)

		allianceMember.AllianceID = allianceID
		allianceMember.AllianceName = allianceName
		uid = memberElem.AttributeValue(model.TEXT_ALLIANCE_MEMBER_ID)
		uid = strings.ReplaceAll(uid, "al-list-", "")

		slog.Debug("member id", "id", uid)

		allianceMember.Name, err = utils.Run(ctx, chromedp.Text(chromedp.CSS(model.TEXT_ALLIANCE_MEMBER_NAME), chromedp.FromNode(memberElem)))
		if err == nil {
			err = utils.Do(ctx,
				utils.GetFloatFromChildElement(model.TEXT_ALLIANCE_MEMBER_CONTRIBUTED_TOTAL, &allianceMember.ContributedTotal, memberElem),
				utils.GetFloatFromChildElement(model.TEXT_ALLIANCE_MEMBER_CONTRIBUTED_PER_DAY, &allianceMember.ContributedPerDay, memberElem),
				utils.GetIntFromChildElement(model.TEXT_ALLIANCE_MEMBER_FLIGHTS, &allianceMember.FlightsTotal, memberElem),
				utils.GetFloatFromChildElement(model.TEXT_ALLIANCE_MEMBER_SEASON_MONEY, &allianceMember.ContributedSeason, memberElem),
			)
		}

		if err != nil {
			slog.Warn("error in Bot.wholeAllianceStats > get member data", "error", err)
		}

		// collect share price separately
		// bc. it could be the "N/A" string
		if err = utils.Do(ctx,
			utils.GetFloatFromChildElement(model.TEXT_ALLIANCE_MEMBER_SHARE_PRICE, &allianceMember.SharePrice, memberElem),
		); err != nil {
			slog.Debug("error in Bot.wholeAllianceStats > get member share price", "allianceMember.Name", allianceMember.Name, "error", err)

			allianceMember.SharePrice = -1.0
		}

		allianceMembersMap[uid] = allianceMember
	}

	return allianceMembersMap, nil
}

func (b *Bot) setAllianceStats(amp map[string]model.AllianceMember) {
	// reset labels in vectors bc. list of alliance members are dynamic
	b.PrometheusMetrics.AllianceMemberSharePrice.Reset()
	b.PrometheusMetrics.AllianceMemberContributedTotal.Reset()
	b.PrometheusMetrics.AllianceMemberContributedPerDay.Reset()
	b.PrometheusMetrics.AllianceMemberContributedSeason.Reset()
	b.PrometheusMetrics.AllianceMemberFlightsTotal.Reset()

	for uid, member := range amp {
		slog.Debug("set alliance member metrics", "uid", uid, "member", member)

		b.PrometheusMetrics.AllianceMemberSharePrice.WithLabelValues(uid, member.Name, member.AllianceID, member.AllianceName).Set(member.SharePrice)
		b.PrometheusMetrics.AllianceMemberContributedTotal.WithLabelValues(uid, member.Name, member.AllianceID, member.AllianceName).Set(member.ContributedTotal)
		b.PrometheusMetrics.AllianceMemberContributedPerDay.WithLabelValues(uid, member.Name, member.AllianceID, member.AllianceName).Set(member.ContributedPerDay)
		b.PrometheusMetrics.AllianceMemberContributedSeason.WithLabelValues(uid, member.Name, member.AllianceID, member.AllianceName).Set(member.ContributedSeason)
		b.PrometheusMetrics.AllianceMemberFlightsTotal.WithLabelValues(uid, member.Name, member.AllianceID, member.AllianceName).Set(float64(member.FlightsTotal))
	}
}
