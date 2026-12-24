package bot

import (
	"context"
	"fmt"
	"log"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/ashokhin/am4bot/internal/config"
	"github.com/ashokhin/am4bot/internal/io"
	"github.com/ashokhin/am4bot/internal/metrics"
	"github.com/ashokhin/am4bot/internal/runreport"
	"github.com/ashokhin/am4bot/internal/utils"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/chromedp/cdproto/browser"
	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/chromedp"
)

// browserCloseTimeout bounds asking Chrome to close at the end of a run.
const browserCloseTimeout = 5 * time.Second

// Bot represents the automation bot with its configuration and state.
type Bot struct {
	Conf              *config.Config
	chromeOpts        []chromedp.ExecAllocatorOption
	AccountBalance    float64
	BudgetMoney       BudgetType
	PrometheusMetrics metrics.Metrics
	Writer            *io.Writer
	ProgressChan      chan struct{}
	HasValidCookies   bool
	// OnRunFinished, when set, gets a report of every run that wasn't
	// interrupted by shutting the bot down.
	OnRunFinished func(context.Context, runreport.Report)
	// serviceFailures counts each service's failed runs in a row.
	serviceFailures map[string]int
}

// Budget defines the budget allocations for different categories.
type BudgetType struct {
	Maintenance float64
	Marketing   float64
	Fuel        float64
}

// New creates a new Bot instance with the provided configuration and Prometheus registry.
func New(conf *config.Config, registry *prometheus.Registry) Bot {
	metrics := metrics.New()
	metrics.RegisterMetrics(registry)
	metrics.StartTimeSeconds.SetToCurrentTime()

	// Setup Chrome options
	opts := setupChromeOptions(conf)

	return Bot{
		Conf:              conf,
		chromeOpts:        opts,
		PrometheusMetrics: *metrics,
	}
}

// deductBudget subtracts amount from both AccountBalance and the given budget category.
func (b *Bot) deductBudget(amount float64, category *float64) {
	b.AccountBalance -= amount
	*category -= amount
}

// ReloadBotConfig reloads the bot's configuration and updates relevant settings.
func (b *Bot) ReloadBotConfig() error {

	slog.Info("reloading Bot configuration")
	// Setup Chrome options
	b.chromeOpts = setupChromeOptions(b.Conf)

	return nil
}

// Run executes the bot's main workflow, including authentication and service tasks.
func (b *Bot) Run(ctx context.Context) error {
	// reload config if changed
	confChanged, err := b.Conf.ReloadConfigIfChanged()
	if err != nil {
		slog.Error("error reloading config", "error", err)
	}

	// if config changed, update Chrome options
	if confChanged {
		slog.Info("updating Bot options due to config change")
		b.ReloadBotConfig()
	}

	timeStart := time.Now()
	report := runreport.Report{StartedAt: timeStart.UTC()}

	err = b.run(ctx, timeStart, &report)

	if b.OnRunFinished != nil && ctx.Err() == nil {
		report.DurationSeconds = time.Since(timeStart).Seconds()
		b.OnRunFinished(ctx, report)
	}

	return err
}

// run is one run of the bot, from starting Chrome to closing it. It fills in
// which services failed and which it didn't get to in report.
func (b *Bot) run(ctx context.Context, timeStart time.Time, report *runreport.Report) error {
	report.NotRun = servicesNotRun(b.Conf.Services, nil)

	slog.Debug("create context with timeout", "timeout_seconds", b.Conf.TimeoutSeconds)

	timeout := time.Duration(b.Conf.TimeoutSeconds) * time.Second

	// Chrome is killed when its own context ends. It outlives the run by a
	// little, so that a run which timed out can still be looked at and Chrome
	// closed in an orderly way.
	browserCtx, cancelBrowser := context.WithTimeout(ctx, timeout+snapshotTimeout+browserCloseTimeout)
	defer cancelBrowser()

	browserCtx, cancelChrome, err := newChromeContext(browserCtx, b.Conf, b.chromeOpts)
	if err != nil {
		b.recordServices(map[string]bool{signInService: true})
		report.Fail(signInService, fmt.Errorf("starting chrome: %w", err))

		return fmt.Errorf("starting chrome: %w", err)
	}
	defer cancelChrome()

	// Start Chrome here: it lives as long as the context of the first action.
	if err := chromedp.Do(browserCtx); err != nil {
		b.recordServices(map[string]bool{signInService: true})
		report.Fail(signInService, fmt.Errorf("starting chrome: %w", err))

		return fmt.Errorf("starting chrome: %w", err)
	}

	taskCtx, cancelTimeout := context.WithDeadline(browserCtx, timeStart.Add(timeout))
	defer cancelTimeout()

	snapshots := &failureSnapshots{dir: failureSnapshotsDir(), browserCtx: browserCtx}
	taskCtx = utils.OnFailure(taskCtx, snapshots.stepFailed)

	slog.Debug("run bot", "start_time", timeStart.UTC())
	slog.Info("start session")
	slog.Debug("navigate", "url", b.Conf.Url)

	signInErr := b.signIn(taskCtx)
	b.recordServices(map[string]bool{signInService: signInErr != nil})

	if signInErr != nil {
		report.Fail(signInService, signInErr)
		report.AddScreenshot(signInService, b.reportedScreenshot(snapshots.serviceFailed(signInService, signInErr)))

		return signInErr
	}

	// service registry — built here because handlers need the `b` receiver
	services := map[string]service{
		"company_stats":  b.companyStats,
		"alliance_stats": b.allianceStats,
		"claim_rewards":  b.claimRewards,
		"staff_morale":   b.staffMorale,
		"hubs":           b.hubs,
		"buy_fuel":       b.fuel,
		"marketing":      b.marketingCompanies,
		"ac_maintenance": b.maintenance,
		"depart":         b.depart,
	}

	failed, servicesErr := runServices(taskCtx, b.Conf.Services, services,
		func(name string, err error) {
			report.Fail(name, err)
			report.AddScreenshot(name, b.reportedScreenshot(snapshots.serviceFailed(name, err)))
		},
		func(ctx context.Context) error { return utils.Do(ctx, utils.RefreshPage()) },
	)
	b.recordServices(failed)
	report.NotRun = servicesNotRun(b.Conf.Services, failed)

	// Chrome's SQLite cookie store flushes via a background timer (~30s after startup).
	// --no-sandbox (required in Docker) changes Chrome's shutdown path so the cookie store
	// is not flushed on exit. We only need to wait when authentication was just performed
	// (new cookies written); if the session was already valid, cookies are unchanged.
	if !b.HasValidCookies {
		if elapsed := time.Since(timeStart); elapsed < 35*time.Second {
			wait := 35*time.Second - elapsed
			slog.Debug("waiting for Chrome cookie flush timer", "elapsed", elapsed, "wait", wait)
			sleepOrDone(taskCtx, wait)
		}
	}

	// Explicitly close Chrome via CDP while the connection is still live.
	// defer cancelAllocator() signals Chrome asynchronously and may not complete
	// a graceful shutdown before the process is killed. Browser.close is best-effort:
	// the connection drops immediately on receipt so an error is expected.
	closeCtx, cancelClose := context.WithTimeout(browserCtx, browserCloseTimeout)
	defer cancelClose()

	if _, err := chromedp.Call(closeCtx, browser.Close, cdp.Empty{}); err != nil {
		slog.Debug("browser.Close", "error", err)
	}

	if servicesErr != nil {
		return servicesErr
	}

	// calculate total duration for Prometheus metric and logging
	duration := time.Since(timeStart)

	slog.Info("run complete", "elapsed_time", fmt.Sprint(duration))

	b.PrometheusMetrics.DurationSeconds.Set(duration.Seconds())
	b.PrometheusMetrics.LastRunTimestampSeconds.SetToCurrentTime()

	return nil
}

// reportedScreenshot returns a screenshot in the form a run is reported with,
// nil if there is none or nobody to report it to.
func (b *Bot) reportedScreenshot(page []byte) []byte {
	if b.OnRunFinished == nil || len(page) == 0 {
		return nil
	}

	small, err := smallScreenshot(page)
	if err != nil {
		slog.Warn("the run is reported without a screenshot of the failure", "error", err)
	}

	return small
}

// signIn opens the game, signs in if the saved session is gone, and reads the
// account balance the services' budgets are based on.
func (b *Bot) signIn(taskCtx context.Context) error {
	if err := chromedp.Do(taskCtx,
		// open URL to initialize session and cookies before authentication
		chromedp.Navigate(b.Conf.Url),
	); err != nil {
		slog.Error("navigate failed", "error", err)

		return err
	}

	// perform authentication
	if err := b.auth(taskCtx); err != nil {
		slog.Error("auth failed", "error", err)

		return err
	}

	// perform money check
	if err := b.money(taskCtx); err != nil {
		slog.Error("money check failed", "error", err)

		return err
	}

	return nil
}

// cdpLoggerOption returns the chromedp logging option based on the debug flag.
func cdpLoggerOption(debug bool) chromedp.ContextOption {
	if debug {
		return chromedp.WithDebugf(log.Printf)
	}

	return chromedp.WithLogf(log.Printf)
}

// getChromedpUserDataDir returns a writable directory for Chrome's profile:
// under the user's cache directory, which a mounted volume can persist, or
// failing that under the temporary one, where the game session is lost with
// the container.
func getChromedpUserDataDir(appName string) string {
	cacheDir, err := os.UserCacheDir()
	if err != nil {
		cacheDir = os.TempDir()
	}

	dir, err := prepareUserDataDir(cacheDir, appName)
	if err != nil {
		slog.Error("Chrome profile directory is not usable, so the game session won't survive a container "+
			"re-creation; check the owner of the mounted volume", "error", err, "uid", os.Getuid())

		dir, err = prepareUserDataDir(os.TempDir(), appName)
		if err != nil {
			slog.Error("no writable directory for the Chrome profile", "error", err)

			return ""
		}
	}

	slog.Info("chrome user data dir", "dir", dir)

	return dir
}

// prepareUserDataDir creates the profile directory under base, checks that
// it can be written to, and removes the singleton lock files a crash or hard
// kill leaves behind: Chrome refuses to start while they exist.
func prepareUserDataDir(base, appName string) (string, error) {
	dir := filepath.Join(base, appName, "chromedp-user-data")

	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}

	probe, err := os.CreateTemp(dir, ".write-test-*")
	if err != nil {
		return "", err
	}

	probe.Close()
	os.Remove(probe.Name())

	for _, lockFile := range []string{"SingletonLock", "SingletonCookie", "SingletonSocket"} {
		path := filepath.Join(dir, lockFile)
		if err := os.Remove(path); err == nil {
			slog.Warn("removed stale Chrome lock file", "file", path)
		}
	}

	return dir, nil
}

// setupChromeOptions configures Chrome options based on the provided configuration.
func setupChromeOptions(conf *config.Config) []chromedp.ExecAllocatorOption {
	// Setup Chrome options
	opts := append(chromedp.DefaultExecAllocatorOptions[:],
		// set the 'chrome_headless: false' config for displaying Chrome window
		chromedp.Flag("headless", conf.ChromeHeadless),
		chromedp.Flag("start-maximized", true),
		chromedp.WindowSize(1920, 1080),
		// disable GPU: Alpine Docker containers have no GPU drivers; without this
		// Chrome logs GPU init errors and may fall back to software rasterizer unreliably
		chromedp.Flag("disable-gpu", true),
		// Both flags are required when running as non-root inside Docker:
		// --no-sandbox disables the renderer sandbox;
		// --disable-setuid-sandbox stops the zygote from trying to create
		// Linux namespaces, which the kernel denies to unprivileged processes.
		chromedp.Flag("no-sandbox", true),
		chromedp.Flag("disable-setuid-sandbox", true),
		chromedp.UserDataDir(getChromedpUserDataDir("am4bot")),
	)

	return opts
}
