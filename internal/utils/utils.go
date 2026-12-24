package utils

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/ashokhin/am4bot/internal/model"
	"github.com/chromedp/chromedp"
	"github.com/prometheus/client_golang/prometheus"
)

// MaskUsername is an anonymization function for logging user name in the logs.
func MaskUsername(userName string) string {
	userNameParts := strings.Split(userName, "@")

	// if it's not an email format then mask the whole string
	if len(userNameParts) == 1 {
		return maskString(userNameParts[0])
	}

	// mask only the user name part of the email
	return fmt.Sprintf("%s@%s", maskString(userNameParts[0]), userNameParts[1])
}

// maskString replaces part of the string with asterisks for anonymization.
func maskString(str string) string {
	switch {
	case len(str) == 3:
		return fmt.Sprintf("%s%s", string(str[0]), strings.Repeat("*", len(str)-1))

	case len(str) > 3:
		return fmt.Sprintf("%s%s%s", string(str[0]), strings.Repeat("*", len(str)-2), string(str[len(str)-1]))
	default:
		return strings.Repeat("*", len(str))
	}
}

// intFromString deletes all non-digit values like words, letters, signs, spaces etc. and returns Integer value.
func intFromString(str string) (int, error) {
	var intValue int
	var err error

	intString := strings.ReplaceAll(strings.Split(str, ".")[0], ",", "")
	allNumRegex := regexp.MustCompile(`(-)?(\d)+`)
	intString = strings.Join(allNumRegex.FindAllString(intString, -1), "")
	intValue, err = strconv.Atoi(intString)
	if err != nil {
		slog.Debug("error in utils.intFromString", "string", str, "error", err)

		return -1, err
	}

	return intValue, nil
}

// floatFromString deletes all non-digit values like words, letters, signs, spaces etc. and returns float value.
func floatFromString(str string) (float64, error) {
	var floatValue float64
	var err error

	floatString := strings.ReplaceAll(str, ",", "")
	allNumRegex := regexp.MustCompile(`(-)?(\d)+(\.\d+)?`)
	floatString = strings.Join(allNumRegex.FindAllString(floatString, -1), "")
	floatValue, err = strconv.ParseFloat(floatString, 64)
	if err != nil {
		slog.Debug("error in utils.floatFromString", "string", str, "error", err)

		return floatValue, err
	}

	return floatValue, nil
}

// RefreshPage reloads the current page and waits until the loading overlay is not visible.
func RefreshPage() chromedp.Action[chromedp.Void] {
	slog.Debug("refresh page")

	return chromedp.Steps(
		chromedp.Reload(),
		chromedp.WaitNotVisible(chromedp.CSS(model.OVERLAY_LOADING)),
		// wait for ending the animation after refresh
		chromedp.Sleep(2*time.Second),
	)
}

// GetIntFromElement is an element query action that retrieves the visible text of the first element
// node matching the selector and converts it to Integer.
func GetIntFromElement(sel string, resultInt *int) chromedp.Action[chromedp.Void] {
	slog.Debug("get integer from element", "element", sel)

	return chromedp.Func(func(ctx context.Context, t *chromedp.Target) error {
		resultStr, err := chromedp.Text(chromedp.CSS(sel))(ctx, t)
		if err != nil {
			return err
		}

		*resultInt, err = intFromString(resultStr)
		if err != nil {
			slog.Debug("error in utils.GetIntFromElement > utils.intFromString",
				"string", resultStr, "error", err)

			return err
		}

		slog.Debug("got integer from element", "value", *resultInt)

		return nil
	})
}

// GetIntFromChildElement is an element query action that retrieves the visible text of a child element
func GetIntFromChildElement(sel string, resultInt *int, node *chromedp.Node) chromedp.Action[chromedp.Void] {
	slog.Debug("get integer from child element", "element", sel)

	return chromedp.Func(func(ctx context.Context, t *chromedp.Target) error {
		resultStr, err := chromedp.Text(chromedp.CSS(sel), chromedp.FromNode(node))(ctx, t)
		if err != nil {
			return err
		}

		*resultInt, err = intFromString(resultStr)
		if err != nil {
			slog.Debug("error in utils.GetIntFromElement > utils.intFromString",
				"string", resultStr, "error", err)

			return err
		}

		slog.Debug("got integer from child element", "value", *resultInt)

		return nil
	})
}

// GetFloatFromElement is an element query action that retrieves the visible text of the first element
// node matching the selector and converts it to Float.
func GetFloatFromElement(sel string, resultFloat *float64) chromedp.Action[chromedp.Void] {
	slog.Debug("get float from element", "element", sel)

	return chromedp.Func(func(ctx context.Context, t *chromedp.Target) error {
		resultStr, err := chromedp.Text(chromedp.CSS(sel))(ctx, t)
		if err != nil {
			return err
		}

		*resultFloat, err = floatFromString(resultStr)
		if err != nil {
			slog.Warn("error in utils.GetFloatFromElement > utils.floatFromString",
				"string", resultStr, "error", err)

			return err
		}

		slog.Debug("got float from element", "value", *resultFloat)

		return nil
	})
}

// GetFloatFromChildElement is an element query action that retrieves the visible text of a child element
func GetFloatFromChildElement(sel string, resultFloat *float64, node *chromedp.Node) chromedp.Action[chromedp.Void] {
	slog.Debug("get float from child element", "element", sel)

	return chromedp.Func(func(ctx context.Context, t *chromedp.Target) error {
		resultStr, err := chromedp.Text(chromedp.CSS(sel), chromedp.FromNode(node))(ctx, t)
		if err != nil {
			return err
		}

		*resultFloat, err = floatFromString(resultStr)
		if err != nil {
			slog.Debug("error in utils.GetFloatFromChildElement > utils.floatFromString",
				"string", resultStr, "error", err)

			return err
		}

		slog.Debug("got float from child element", "value", *resultFloat)

		return nil
	})
}

// ClickElement sends a mouse click event to the first element matching the selector.
// It waits for 2 seconds after the click.
// This function returns a chromedp.Action to be used in a chromedp.Do call.
func ClickElement(sel string) chromedp.Action[chromedp.Void] {
	slog.Debug("click element", "element", sel)

	return chromedp.Steps(
		chromedp.Click(chromedp.CSS(sel)),
		chromedp.Sleep(2*time.Second),
	)
}

// DoClickElement sends a mouse click event to the first element matching the selector.
// It waits for 2 seconds after the click.
// This function executes the click immediately using the provided context.
func DoClickElement(ctx context.Context, sel string) error {
	slog.Debug("click element", "element", sel)

	if err := Do(ctx,
		chromedp.Click(chromedp.CSS(sel)),
		chromedp.Sleep(2*time.Second),
	); err != nil {
		slog.Warn("error in utils.DoClickElement", "error", err)

		return err
	}

	return nil
}

// IsElementVisible checks if an element matching the selector is visible on the page.
func IsElementVisible(ctx context.Context, sel string, waitTimeoutArgs ...int) bool {
	slog.Debug("check if element is visible", "element", sel)

	// define default timeout
	waitTimeout := 2 * time.Second

	if len(waitTimeoutArgs) > 0 {
		waitTimeout = time.Duration(waitTimeoutArgs[0]) * time.Second
	}

	// create a local context with timeout
	ctx, cancel := context.WithTimeout(ctx, waitTimeout)
	defer cancel()

	// wait for 2 seconds for the element to be visible
	// if element is not found then return false - element is not visible
	if err := chromedp.Do(ctx,
		chromedp.WaitVisible(chromedp.CSS(sel)),
	); err != nil {
		// if not found for the ctx timeout then return false - element is not visible
		slog.Debug("error in utils.IsElementVisible", "selector", sel, "error", err)

		return false
	}

	slog.Debug("element is visible", "selector", sel)

	return true
}

// IsSubElementVisible checks if a sub-element matching the selector is visible within a given node.
func IsSubElementVisible(ctx context.Context, sel string, node *chromedp.Node) bool {
	slog.Debug("check if sub-element is visible", "element", sel)

	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()

	nodesList, err := chromedp.Run(ctx, chromedp.Nodes(chromedp.CSSAll(sel), chromedp.FromNode(node), chromedp.AtLeast(0)))
	if err != nil {
		// if not found for the ctx timeout then return false - element is not visible
		slog.Debug("error in utils.IsSubElementVisible", "selector", sel, "error", err)

		return false
	}

	slog.Debug("current nodesList", "len", len(nodesList))

	// if 1 or more elements found then return true - element is visible
	return len(nodesList) > 0
}

// ParseDurationStringToSeconds parses a duration string in the format "HH:MM:SS" and returns the total number of seconds.
func ParseDurationStringToSeconds(durationStr string) (int, error) {
	var totalSeconds int

	slog.Debug("parse duration string to seconds", "string", durationStr)
	// define origin time for duration calculation as 00:00:00 UTC
	origin := time.Date(0, 1, 1, 0, 0, 0, 0, time.UTC)
	// define time layout for parsing duration string
	timeLayout := "15:04:05"

	parsedTime, err := time.Parse(timeLayout, durationStr)
	if err != nil {
		slog.Warn("error parsing duration string", "string", durationStr, "error", err)

		return -1, err
	}

	// calculate duration from origin to parsed time
	duration := parsedTime.Sub(origin)
	totalSeconds = int(duration.Seconds())

	slog.Debug("parsed duration string to seconds", "seconds", totalSeconds)

	return totalSeconds, nil
}

// settableGauge is what SetPromGaugeNonNeg needs of a gauge, met by both
// prometheus.Gauge and metrics.ReadGauge.
type settableGauge interface {
	Desc() *prometheus.Desc
	Set(value float64)
}

// SetPromGaugeNonNeg sets the Prometheus Gauge metric to the specified value if it is non-negative.
func SetPromGaugeNonNeg(promMetric settableGauge, value float64) {

	if value < 0 {
		slog.Error("value for Prometheus metric is negative", "metric", promMetric.Desc().String(), "value", value)

		return
	}

	promMetric.Set(value)
}

// AtoiSafe converts a numeric string (integer or float) to an int, rounding floats
// to the nearest integer. Returns -1 if the string cannot be parsed.
func AtoiSafe(str string) int {
	floatValue, err := strconv.ParseFloat(str, 64)
	if err != nil {
		slog.Warn("error in utils.AtoiSafe", "string", str, "error", err)

		return -1
	}

	return int(math.Round(floatValue))
}

// depArrPattern matches the "dep"/"arr" airport ID query parameters embedded in a
// route search result row's onclick attribute, e.g.
// "Ajax('route_research_route.php?dep=2399&amp;arr=3425','rDetails')".
var depArrPattern = regexp.MustCompile(`dep=(\d+)&(?:amp;)?arr=(\d+)`)

// ParseDepArr extracts the departure and arrival airport IDs from a route search
// result row's onclick attribute. Returns an error if the pattern is not found.
func ParseDepArr(onclick string) (depID int, arrID int, err error) {
	matches := depArrPattern.FindStringSubmatch(onclick)
	if matches == nil {
		return 0, 0, fmt.Errorf("dep/arr IDs not found in onclick attribute: %s", onclick)
	}

	depID, err = strconv.Atoi(matches[1])
	if err != nil {
		return 0, 0, fmt.Errorf("parsing dep ID: %w", err)
	}

	arrID, err = strconv.Atoi(matches[2])
	if err != nil {
		return 0, 0, fmt.Errorf("parsing arr ID: %w", err)
	}

	return depID, arrID, nil
}
