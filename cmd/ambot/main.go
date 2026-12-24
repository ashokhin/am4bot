package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/ashokhin/am4bot/internal/bot"
	"github.com/ashokhin/am4bot/internal/config"
	"github.com/ashokhin/am4bot/internal/runreport"

	"github.com/alecthomas/kingpin/v2"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	versionCollector "github.com/prometheus/client_golang/prometheus/collectors/version"
	"github.com/prometheus/common/promslog"
	"github.com/prometheus/common/promslog/flag"
	"github.com/prometheus/common/version"
	"github.com/robfig/cron/v3"
)

const (
	APP_NAME             string = "ambot"
	EXPORTER_NAME        string = "ambot_exporter"
	EXPORTER_NAMESPACE   string = "am4"
	MAX_RESTORE_ATTEMPTS int    = 5
)

var (
	configFile   = kingpin.Flag("app.config", "YAML file with configuration.").Short('c').Default("config.yaml").String()
	webAddr      = kingpin.Flag("web.listen-address", "Addresses on which to expose metrics and web interface.").Default(":9150").String()
	webTelemetry = kingpin.Flag("web.telemetry-path", "Path under which to expose metrics.").Default("/metrics").String()

	// Alternate config source for nodes hosted through the multi-tenant
	// control plane: fetch config from apiserver's internal endpoint
	// instead of reading --app.config. Standalone/OSS users leave these
	// unset and nothing changes. All three are required together when any
	// one is set (checked in main, since kingpin has no "these three go
	// together" constraint).
	configAPIURL = kingpin.Flag("config-api-url", "Base URL of apiserver's internal config endpoint (e.g. http://apiserver:8080). If set, config is fetched from there (using --node-id and --node-token) instead of --app.config.").
			Envar("CONFIG_API_URL").String()
	nodeID = kingpin.Flag("node-id", "This node's id in the control plane, used with --config-api-url.").
		Envar("NODE_ID").Int64()
	nodeToken = kingpin.Flag("node-token", "Bearer token authenticating as --node-id. Prefer the NODE_TOKEN environment variable over this flag so it doesn't appear in `ps`.").
			Envar("NODE_TOKEN").String()
)

func main() {
	var err error
	var conf *config.Config

	promslogConfig := &promslog.Config{}
	flag.AddFlags(kingpin.CommandLine, promslogConfig)
	kingpin.Version(version.Print(APP_NAME))
	kingpin.HelpFlag.Short('h')
	kingpin.Parse()

	// Log to stdout (promslog defaults to stderr). Under the journald log
	// driver, stderr is recorded at PRIORITY=err, which makes journalctl
	// render every ordinary "level=info" line as an error. stdout lands at
	// PRIORITY=info instead.
	promslogConfig.Writer = os.Stdout

	logger := promslog.New(promslogConfig)
	slog.SetDefault(logger)

	slog.Info(fmt.Sprintf("starting application %s", APP_NAME), "version", version.Info())
	slog.Info("build context", "build_context", version.BuildContext())

	// load configuration: from apiserver if --config-api-url (and its
	// companions) are set, otherwise the usual local YAML file.
	switch {
	case *configAPIURL != "":
		if *nodeID == 0 || *nodeToken == "" {
			slog.Error("config loading error", "error", "--node-id and --node-token are required together with --config-api-url")

			os.Exit(1)
		}

		conf, err = config.NewFromAPI(*configAPIURL, *nodeID, *nodeToken)
	default:
		var confPath string
		confPath, err = filepath.Abs(*configFile)

		if err == nil {
			conf, err = config.New(confPath)
		}
	}

	if err != nil {
		slog.Error("config loading error", "error", err)

		os.Exit(1)
	}

	conf.PromslogConfig = promslogConfig

	// The CLI's "log.level" and config's "log_level" by default are both "info"
	// if they are not - check further
	if conf.PromslogConfig.Level.String() != conf.LogLevel {
		// If CLI's "log.level" is not default (info) then prioritize CLI's value
		if conf.PromslogConfig.Level.String() != "info" {
			slog.Info("set log level from CLI", "log.level", conf.PromslogConfig.Level.String())

		} else { // else - set "log_level" from config
			slog.Info("set log level from config", "log_level", conf.LogLevel)

			conf.PromslogConfig.Level.Set(conf.LogLevel)
		}
	}

	// The CLI's "web.listen-address" and config's "prometheus_address" by default are both ":9150"
	// if they are not - check further
	if *webAddr != conf.PrometheusAddress {
		// If CLI's "web.listen-address" is not default (:9150) then prioritize CLI's value
		if *webAddr != ":9150" {
			slog.Info("set Prometheus address from CLI", "address", *webAddr)

		} else { // else - set "prometheus_address" from config
			slog.Info("set Prometheus address from config", "address", conf.PrometheusAddress)

			*webAddr = conf.PrometheusAddress
		}
	}

	// metrics of the process itself, published from the start
	processRegistry := prometheus.NewRegistry()
	processRegistry.MustRegister(versionCollector.NewCollector(APP_NAME))
	processRegistry.MustRegister(collectors.NewGoCollector())

	// create Bot object with loaded configuration
	botRegistry := prometheus.NewRegistry()
	bot := bot.New(conf, botRegistry)
	botMetrics := &heldGatherer{gatherer: botRegistry}

	if *configAPIURL != "" {
		reports := runreport.NewClient(*configAPIURL, *nodeID, *nodeToken)
		bot.OnRunFinished = func(ctx context.Context, report runreport.Report) {
			// only the history misses a run: the game doesn't depend on it
			if err := reports.Send(ctx, report); err != nil {
				slog.Warn("run not (fully) reported to the control plane", "error", err)
			}
		}
	}

	// cancel the context on SIGINT/SIGTERM for graceful shutdown
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Asking for a run outside the schedule. Caught from the start, because
	// the signal would otherwise end the process.
	runRequests := make(chan os.Signal, 1)
	notifyRunRequests(runRequests)

	// Listen before the first run, which can take minutes: until then the
	// container health check fails and Prometheus sees the node as down.
	listener, err := net.Listen("tcp", *webAddr)
	if err != nil {
		slog.Error("error in http server", "error", err)

		os.Exit(1)
	}

	slog.Info(fmt.Sprintf("starting Prometheus exporter %s", EXPORTER_NAME), "address", *webAddr, "location", *webTelemetry)

	// configure HTTP server with sane timeouts for Prometheus scraping
	srv := &http.Server{
		Handler:           newExporterHandler(prometheus.Gatherers{processRegistry, botMetrics}, *webTelemetry),
		ReadHeaderTimeout: 10 * time.Second,
	}

	// serve in a goroutine so we can run the bot and wait for shutdown signals
	go func() {
		if err := srv.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("error in http server", "error", err)

			os.Exit(1)
		}
	}()

	// start it once in the blocking mode (not inside a goroutine)
	// for collecting initial Prometheus metrics
	if err := bot.Run(ctx); err != nil {
		slog.Warn("error in Bot.Run", "error", err)

		bot.PrometheusMetrics.Up.Set(0)
	} else {
		bot.PrometheusMetrics.Up.Set(1)
	}

	// now start it inside "cronjob" (goroutine with schedule)
	// create cron object
	c := cron.New()
	// add counter for restore attempts after error
	restoreAttemptsCount := 0
	// runMu serializes actual bot runs: with multiple schedules and/or
	// jitter, two triggers can land close enough to overlap. A run already
	// in progress makes a newly triggered one skip rather than race the
	// same Chrome session.
	var runMu sync.Mutex
	// entryIDs holds one entry per configured schedule, used below to log
	// the earliest upcoming run across all of them.
	entryIDs := make([]cron.EntryID, 0, len(bot.Conf.CronSchedules))

	nextRuns := &nextRunTracker{
		set:  bot.PrometheusMetrics.NextScheduledRunTimestampSeconds.Set,
		next: func() time.Time { return nextScheduledRun(c, entryIDs) },
	}

	// startRun runs the bot. It returns false, right away, if a previous run
	// is still in progress.
	startRun := func() bool {
		if !runMu.TryLock() {
			slog.Warn("previous run still in progress, skipping this trigger")

			return false
		}
		defer runMu.Unlock()

		slog.Info("start job", "start_time", time.Now().UTC())

		nextRuns.started()

		err := bot.Run(ctx)
		nextRun := nextRuns.finished()

		if err != nil {
			// failed run increases counter
			restoreAttemptsCount++
			bot.PrometheusMetrics.Up.Set(0)

			slog.Error("error in Bot.Run", "restore_attempts_count", restoreAttemptsCount, "max_attempts", MAX_RESTORE_ATTEMPTS, "error", err)

			if restoreAttemptsCount >= MAX_RESTORE_ATTEMPTS {
				slog.Error("max restore attempts count has been reached. Exit.")

				os.Exit(1)
			}

			slog.Error("job has been failed", "end_time", time.Now().UTC(), "next_run", nextRun)
		} else {
			// successful run resets counter
			restoreAttemptsCount = 0
			bot.PrometheusMetrics.Up.Set(1)

			slog.Info("job has been done", "end_time", time.Now().UTC(), "next_run", nextRun)
		}

		return true
	}

	// runJob is shared by every schedule entry. It applies the configured
	// "floating start" jitter before the run.
	runJob := func() {
		if bot.Conf.CronJitterSeconds > 0 {
			delay := time.Duration(rand.IntN(bot.Conf.CronJitterSeconds+1)) * time.Second
			slog.Info("floating start delay", "delay", delay)
			nextRuns.triggered(time.Now().Add(delay))

			select {
			case <-ctx.Done():
				return
			case <-time.After(delay):
			}
		}

		// A run asked for by hand isn't reported as skipped: the one in
		// progress is as good.
		if dueAt := time.Now().UTC(); !startRun() && bot.OnRunFinished != nil {
			bot.OnRunFinished(ctx, runreport.Report{StartedAt: dueAt, Skipped: true})
		}
	}

	// register the shared job against every configured schedule
	for _, schedule := range bot.Conf.CronSchedules {
		entryID, err := c.AddFunc(schedule, runJob)
		if err != nil {
			slog.Error("error scheduling cron job", "schedule", schedule, "error", err)

			os.Exit(1)
		}

		entryIDs = append(entryIDs, entryID)
	}

	// start cron object, schedule jobs
	c.Start()

	// Set once here for the window before the FIRST trigger fires:
	// nextRuns keeps it current on every trigger after that (see
	// above). Without this, the metric would read 0 (an unset Gauge's
	// zero value) until the first scheduled run, which a naive alert
	// rule could misread as "already overdue".
	initialNextRun := nextScheduledRun(c, entryIDs)
	bot.PrometheusMetrics.NextScheduledRunTimestampSeconds.Set(float64(initialNextRun.Unix()))

	// The first run is over and the schedule is known.
	botMetrics.release()

	slog.Info("job scheduled", "schedules", bot.Conf.CronSchedules, "jitter_seconds", bot.Conf.CronJitterSeconds,
		"next_run", initialNextRun)

	// what was asked for during the first run has just been done
	select {
	case <-runRequests:
	default:
	}

	// block until a shutdown signal cancels the context
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
		case <-runRequests:
			slog.Info("run requested outside the schedule")

			go startRun()
		}
	}

	slog.Info("shutdown signal received, stopping")

	// stop the cron scheduler from starting new jobs
	cronCtx := c.Stop()
	<-cronCtx.Done()

	// a run started on request isn't one of cron's jobs
	runMu.Lock()

	// gracefully shut down the HTTP server
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := srv.Shutdown(shutdownCtx); err != nil {
		slog.Error("error during HTTP server shutdown", "error", err)
	}

	slog.Info("shutdown complete")
}

// nextScheduledRun returns the earliest upcoming run time across all given
// cron entries (relevant once multiple schedules are configured).
func nextScheduledRun(c *cron.Cron, entryIDs []cron.EntryID) time.Time {
	var next time.Time

	for _, id := range entryIDs {
		entryNext := c.Entry(id).Next
		if entryNext.IsZero() {
			continue
		}

		if next.IsZero() || entryNext.Before(next) {
			next = entryNext
		}
	}

	return next
}
