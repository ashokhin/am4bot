package bot

import (
	"context"
	"fmt"
	"log/slog"
	"math"

	"github.com/ashokhin/am4bot/internal/model"
	"github.com/ashokhin/am4bot/internal/utils"
	"github.com/chromedp/chromedp"
)

// depart handles the departure of all available aircraft from the fleet.
func (b *Bot) depart(ctx context.Context) error {
	slog.Info("depart all available aircraft")

	// get the number of aircraft ready for departure
	aircraftReadyForDepart, err := b.getReadyForDepart(ctx)
	if err != nil {
		return fmt.Errorf("depart: %w", err)
	}

	// calculate maximum retries, because the "Depart" button may process only 20 aircraft at a time
	// also to avoid infinite loops when aircraft has been grounded
	maxRetries := int(math.Round(float64(aircraftReadyForDepart)/20) + 1)

	// loop until all aircraft have departed or maximum retries reached
	for (aircraftReadyForDepart > 0) && (maxRetries > 0) {
		slog.Info("depart available aircraft", "ready to depart", aircraftReadyForDepart, "depart retries", maxRetries)

		// If the button isn't there (a slow-rendering popup, an unexpected
		// page state), DoClickElement would wait its full step timeout for
		// it on every iteration. Check first, with a shorter bound.
		if !utils.IsElementVisible(ctx, model.BUTTON_FI_DEPART_ALL) {
			slog.Warn("depart: \"Depart All\" button not visible, stopping this iteration", "ready to depart", aircraftReadyForDepart)

			break
		}

		// click the "Depart All" button
		utils.DoClickElement(ctx, model.BUTTON_FI_DEPART_ALL)
		// get the number of aircraft still ready for departure
		availableAfterDepart, err := b.getReadyForDepart(ctx)
		if err != nil {
			return fmt.Errorf("depart: %w", err)
		}

		departedThisIteration := aircraftReadyForDepart - availableAfterDepart

		slog.Info("aircraft departed", "count", departedThisIteration)

		// FlightsDepartedTotal counts what THIS node's depart service
		// actually dispatched, unlike am4_stats_flights_operated_total
		// (the whole airline account's lifetime total, read off a game
		// page - see that gauge's own doc comment in
		// internal/metrics/prometheus.go) - only add a positive count;
		// a stuck/grounded aircraft can leave availableAfterDepart >=
		// aircraftReadyForDepart, and a Counter must never go backwards.
		if departedThisIteration > 0 {
			b.PrometheusMetrics.FlightsDepartedTotal.Add(float64(departedThisIteration))
		}

		aircraftReadyForDepart = availableAfterDepart

		maxRetries--

		// try to buy fuel after each depart iteration
		if err := b.fuel(ctx); err != nil {
			slog.Error("failed to refuel during depart iteration", "error", err)
		}
	}

	// the checks above take the end of the run for a missing button or a
	// failed refuel, so don't report the flights left behind as a success.
	// With none left only the last refuel was cut short; the next run does it.
	if err := ctx.Err(); err != nil && aircraftReadyForDepart > 0 {
		return fmt.Errorf("depart: run ended with %d aircraft ready to depart: %w", aircraftReadyForDepart, err)
	}

	return nil
}

// getReadyForDepart retrieves the number of aircraft ready for departure from
// the fleet interface. It counts the rows in the "landed" list rather than
// reading the number on the "Depart" button, because that number caps at 20
// even when far more aircraft are ready — which previously made depart() stop
// after only ~40 aircraft on large fleets.
//
// A grounded aircraft (maintenance overdue, audit, etc.) sits in this same
// landed list but can't actually depart - LIST_FI_LANDED's own selector
// excludes it (see model/css.go). Counting it here used to make depart()
// believe an aircraft the "Depart All" button won't move was still ready,
// clicking that inert button every iteration until the whole run timed out.
func (b *Bot) getReadyForDepart(ctx context.Context) (int, error) {
	// AtLeast(0): an empty landed list is a valid state, not an error.
	landedRows, err := utils.Run(ctx, chromedp.Nodes(chromedp.CSSAll(model.LIST_FI_LANDED), chromedp.AtLeast(0)))
	if err != nil {
		return 0, fmt.Errorf("count aircraft ready to depart: %w", err)
	}

	return len(landedRows), nil
}
