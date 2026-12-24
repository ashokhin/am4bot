// Command apiserver is the HTTP backend for the multi-tenant control
// plane's React frontend. It owns the Postgres database (users, VPN
// identities, nodes) and authentication; it never touches Docker or
// Ansible directly - provisioning nodes is a separate orchestrator
// service's job, kept out of this process on purpose.
package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/alecthomas/kingpin/v2"
	"github.com/prometheus/common/version"

	"github.com/ashokhin/am4bot/internal/api"
	"github.com/ashokhin/am4bot/internal/auth"
	"github.com/ashokhin/am4bot/internal/notify"
	"github.com/ashokhin/am4bot/internal/secrets"
	"github.com/ashokhin/am4bot/internal/store"
	"github.com/ashokhin/am4bot/internal/telegram"
	"github.com/ashokhin/am4bot/internal/webui"
)

const appName = "apiserver"

var (
	listenAddr = kingpin.Flag("web.listen-address", "Address the PUBLIC listener (UI + /api/*) listens on -- what your reverse proxy points at.").
			Default(":8080").String()
	internalListenAddr = kingpin.Flag("internal.listen-address", "Address the INTERNAL listener (/internal/*, used by ambot containers and orchestrator) listens on. Deliberately a separate port from --web.listen-address -- never point a public reverse proxy at it, see docs/multi-tenant-hosting.md's Architecture section.").
				Envar("INTERNAL_LISTEN_ADDRESS").Default(":8081").String()
	webRoutePrefix = kingpin.Flag("web.route-prefix", "Mount the PUBLIC listener (UI + /api/*) under this path instead of \"/\", e.g. \"/app\" -- same idea as Prometheus'/Grafana's own route-prefix: lets a reverse proxy serve this UI and other services on the same port/domain with no path-rewriting rules. Never affects the INTERNAL listener. Must start with \"/\" and not end with one.").
			Envar("WEB_ROUTE_PREFIX").Default("").String()
	trustedProxies = kingpin.Flag("web.trusted-proxies", "Comma-separated IPs/CIDRs of reverse proxies allowed to tell apiserver a request's real client address via X-Forwarded-For. Only a connection whose direct peer is in this list has that header honored (otherwise it is ignored, since anyone can forge it); empty (the default) trusts nothing. Without this, behind a reverse proxy every request appears to come from the proxy's own address, so login activity shows that address and the per-IP login ban applies to all users at once.").
			Envar("TRUSTED_PROXIES").Default("").String()
	publicOrigin = kingpin.Flag("web.public-origin", "This deployment's externally-reachable origin (scheme + host, e.g. \"https://example.com\", no path), required for WebAuthn/passkeys. Empty (the default) disables passkey sign-in entirely rather than guessing it from a request's Host header.").
			Envar("PUBLIC_ORIGIN").Default("").String()
	databaseURL = kingpin.Flag("database-url", "Postgres connection string.").
			Envar("DATABASE_URL").Required().String()
	secretsMasterKey = kingpin.Flag("secrets-master-key", "Base64 AES-256 key for encrypting node/VPN credentials at rest (generate with internal/secrets.GenerateKey).").
				Envar("SECRETS_MASTER_KEY").Required().String()
	jwtSigningKey = kingpin.Flag("jwt-signing-key", "Base64 key for signing session tokens (generate with internal/auth.GenerateSigningKey).").
			Envar("JWT_SIGNING_KEY").Required().String()
	cookieSecure = kingpin.Flag("cookie-secure", "Mark the session cookie Secure (HTTPS-only). Disable only for local plain-HTTP development.").
			Default("true").Bool()
	orchestratorToken = kingpin.Flag("orchestrator-token", "Shared secret cmd/orchestrator authenticates its provisioning requests with.").
				Envar("ORCHESTRATOR_TOKEN").Required().String()
	targetHosts = kingpin.Flag("target-host", "An Ansible inventory host newly provisioned nodes may be assigned to. Repeatable; assignment is round-robin by node id.").
			Envar("TARGET_HOSTS").Required().Strings()
	prometheusPortRangeStart = kingpin.Flag("prometheus-port-range-start", "Start of the port range allocated to nodes' Prometheus endpoints.").
					Default("9200").Int()
	prometheusPortRangeEnd = kingpin.Flag("prometheus-port-range-end", "End (inclusive) of the port range allocated to nodes' Prometheus endpoints.").
				Default("9299").Int()
	loginHistoryRetentionDays = kingpin.Flag("retention.login-history-days", "Days to keep sign-in history (login attempts and past bans) before deleting it. 0 keeps it forever.").
					Envar("RETENTION_LOGIN_HISTORY_DAYS").Default("90").Int()
	operationsRetentionDays = kingpin.Flag("retention.operations-days", "Days to keep finished (succeeded or failed) node operations before deleting them. Pending and running ones are never deleted. 0 keeps them forever.").
				Envar("RETENTION_OPERATIONS_DAYS").Default("30").Int()
	auditRetentionDays = kingpin.Flag("retention.audit-days", "Days to keep the audit log (every change made through the API) shown on the admin's Audit log page. 0 keeps it forever.").
				Envar("RETENTION_AUDIT_DAYS").Default("365").Int()
	runsRetentionDays = kingpin.Flag("retention.runs-days", "Days to keep each node's run history. 0 keeps it forever.").
				Envar("RETENTION_RUNS_DAYS").Default("30").Int()
	screenshotsRetentionDays = kingpin.Flag("retention.screenshots-days", "Days to keep the screenshots of failures shown in the run history. 0 keeps them as long as the run.").
					Envar("RETENTION_SCREENSHOTS_DAYS").Default("7").Int()
	telegramBotToken = kingpin.Flag("telegram.bot-token", "Token of a Telegram bot (from @BotFather) that lets users opt in to notifications about their nodes. Prefer the environment variable so it doesn't appear in `ps`. Empty (the default) turns the feature off.").
				Envar("TELEGRAM_BOT_TOKEN").Default("").String()
	telegramAPIURL = kingpin.Flag("telegram.api-url", "Telegram Bot API server, for those who run their own.").
			Envar("TELEGRAM_API_URL").Default(telegram.DefaultAPIURL).String()
)

// retentionInterval is how often runRetention prunes old history.
const retentionInterval = time.Hour

func main() {
	kingpin.Version(version.Print(appName))
	kingpin.Parse()

	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))
	slog.SetDefault(logger)

	slog.Info("build info", "version", version.Version, "revision", version.GetRevision())

	if err := run(); err != nil {
		slog.Error("fatal error", "error", err)
		os.Exit(1)
	}
}

func run() error {
	masterKey, err := secrets.KeyFromBase64(*secretsMasterKey)
	if err != nil {
		return fmt.Errorf("secrets master key: %w", err)
	}

	encryptor, err := secrets.NewEncryptor(masterKey)
	if err != nil {
		return fmt.Errorf("creating encryptor: %w", err)
	}

	// Same "base64 key in an env var" pattern as the secrets master key
	// above, but a different size (see auth.GenerateSigningKey) - decoded
	// directly rather than via secrets.KeyFromBase64, which enforces
	// secrets.KeySize specifically.
	signingKey, err := base64.StdEncoding.DecodeString(*jwtSigningKey)
	if err != nil {
		return fmt.Errorf("jwt signing key: decoding base64: %w", err)
	}

	tokens, err := auth.NewTokenManager(signingKey)
	if err != nil {
		return fmt.Errorf("creating token manager: %w", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	st, err := store.Open(ctx, *databaseURL)
	if err != nil {
		return fmt.Errorf("opening store: %w", err)
	}
	defer st.Close()

	if _, err := ensureBootstrapAdmin(ctx, st); err != nil {
		return fmt.Errorf("ensuring bootstrap admin: %w", err)
	}

	if err := validateRoutePrefix(*webRoutePrefix); err != nil {
		return fmt.Errorf("--web.route-prefix: %w", err)
	}

	trustedProxyNets, err := parseTrustedProxies(*trustedProxies)
	if err != nil {
		return fmt.Errorf("--web.trusted-proxies: %w", err)
	}

	// The DistFS root has one extra "dist" path segment (see
	// internal/webui.embed.go's own doc comment on why go:embed can't
	// embed web/dist directly) - fs.Sub strips it so the SPA file server
	// sees index.html etc. at the FS root, matching how they'll actually
	// be requested.
	uiFS, err := fs.Sub(webui.DistFS, "dist")
	if err != nil {
		return fmt.Errorf("preparing embedded UI filesystem: %w", err)
	}

	var notifier *notify.Notifier

	if *telegramBotToken != "" {
		notifier = notify.New(st, telegram.NewClient(*telegramAPIURL, *telegramBotToken), nodePageURL(*publicOrigin, *webRoutePrefix))

		go notifier.Run(ctx)
	}

	publicHandler, internalHandler, err := api.NewServer(st, tokens, encryptor, uiFS, api.ServerOptions{
		CookieSecure:             *cookieSecure,
		OrchestratorToken:        *orchestratorToken,
		TargetHosts:              *targetHosts,
		PrometheusPortRangeStart: *prometheusPortRangeStart,
		PrometheusPortRangeEnd:   *prometheusPortRangeEnd,
		RoutePrefix:              *webRoutePrefix,
		TrustedProxies:           trustedProxyNets,
		PublicOrigin:             *publicOrigin,
		Notifier:                 notifier,
	})
	if err != nil {
		return fmt.Errorf("building server: %w", err)
	}

	// WriteTimeout/IdleTimeout/MaxHeaderBytes, on top of ReadHeaderTimeout,
	// close off slowloris-style resource exhaustion: a client that reads
	// its response slowly, or that just holds an idle keep-alive
	// connection open, would otherwise occupy a connection indefinitely
	// once past ReadHeaderTimeout's own window.
	publicSrv := &http.Server{
		Addr:              *listenAddr,
		Handler:           publicHandler,
		ReadHeaderTimeout: 10 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    1 << 20, // 1 MiB
	}
	internalSrv := &http.Server{
		Addr:              *internalListenAddr,
		Handler:           internalHandler,
		ReadHeaderTimeout: 10 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    1 << 20, // 1 MiB
	}

	if *loginHistoryRetentionDays < 0 || *operationsRetentionDays < 0 || *auditRetentionDays < 0 || *runsRetentionDays < 0 ||
		*screenshotsRetentionDays < 0 {
		return errors.New("--retention.* days must not be negative")
	}

	retention := store.RetentionPolicy{
		LoginHistory:       time.Duration(*loginHistoryRetentionDays) * 24 * time.Hour,
		FinishedOperations: time.Duration(*operationsRetentionDays) * 24 * time.Hour,
		AuditLog:           time.Duration(*auditRetentionDays) * 24 * time.Hour,
		Runs:               time.Duration(*runsRetentionDays) * 24 * time.Hour,
		Screenshots:        time.Duration(*screenshotsRetentionDays) * 24 * time.Hour,
	}
	go runRetention(ctx, func(ctx context.Context) (store.PruneResult, error) {
		return st.PruneHistory(ctx, retention)
	}, retentionInterval)

	go func() {
		<-ctx.Done()
		slog.Info("shutdown signal received, stopping")

		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		var wg sync.WaitGroup

		for _, srv := range []*http.Server{publicSrv, internalSrv} {
			wg.Add(1)

			go func(srv *http.Server) {
				defer wg.Done()

				if err := srv.Shutdown(shutdownCtx); err != nil {
					slog.Error("error during HTTP server shutdown", "address", srv.Addr, "error", err)
				}
			}(srv)
		}

		wg.Wait()
	}()

	serveErrs := make(chan error, 2)

	go func() {
		slog.Info(fmt.Sprintf("starting %s (public)", appName), "address", *listenAddr)

		if err := publicSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serveErrs <- fmt.Errorf("public http server: %w", err)

			return
		}

		serveErrs <- nil
	}()

	go func() {
		slog.Info(fmt.Sprintf("starting %s (internal)", appName), "address", *internalListenAddr)

		if err := internalSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serveErrs <- fmt.Errorf("internal http server: %w", err)

			return
		}

		serveErrs <- nil
	}()

	var firstErr error
	for range 2 {
		if err := <-serveErrs; err != nil && firstErr == nil {
			firstErr = err
		}
	}

	if firstErr != nil {
		return firstErr
	}

	slog.Info("shutdown complete")

	return nil
}

// bootstrapAdminLogin is the first-run admin account's login. Its
// password is random (see ensureBootstrapAdmin), so knowing the login
// alone gets nobody in, and the per-IP login bans (see internal/api's
// LoginGuard) mean knowing it isn't enough to lock the admin out either.
const bootstrapAdminLogin = "admin"

// bootstrapPasswordBytes is how much randomness the first-run admin
// password carries: 18 bytes, 24 characters once base64url-encoded.
const bootstrapPasswordBytes = 18

// validateRoutePrefix enforces --web.route-prefix's documented shape
// before it ever reaches api.NewServer - "" (disabled) is always fine;
// anything else must start with "/" and not end with one, matching how
// http.StripPrefix and the index.html asset-path rewrite (see
// internal/api/static.go's rewriteIndexHTML) both expect to concatenate
// it directly onto a path that already starts with "/".
func validateRoutePrefix(prefix string) error {
	if prefix == "" {
		return nil
	}

	if !strings.HasPrefix(prefix, "/") {
		return fmt.Errorf("must start with \"/\", got %q", prefix)
	}

	if strings.HasSuffix(prefix, "/") {
		return fmt.Errorf("must not end with \"/\", got %q", prefix)
	}

	return nil
}

// nodePageURL returns a function giving the address of a node's page, or an
// empty one when the deployment's own origin isn't configured.
func nodePageURL(origin, routePrefix string) func(nodeID int64) string {
	return func(nodeID int64) string {
		if origin == "" {
			return ""
		}

		return fmt.Sprintf("%s%s/nodes/%d", strings.TrimSuffix(origin, "/"), routePrefix, nodeID)
	}
}

// parseTrustedProxies parses --web.trusted-proxies: a comma-separated list
// of IPs and/or CIDRs. A bare IP becomes a single-address network. "" is
// fine and means "trust no proxy".
func parseTrustedProxies(raw string) ([]*net.IPNet, error) {
	var nets []*net.IPNet

	for _, entry := range strings.Split(raw, ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}

		if !strings.Contains(entry, "/") {
			ip := net.ParseIP(entry)
			if ip == nil {
				return nil, fmt.Errorf("%q is not an IP address or CIDR", entry)
			}

			bits := 128
			if ip.To4() != nil {
				bits = 32
			}

			nets = append(nets, &net.IPNet{IP: ip, Mask: net.CIDRMask(bits, bits)})

			continue
		}

		_, n, err := net.ParseCIDR(entry)
		if err != nil {
			return nil, fmt.Errorf("%q is not an IP address or CIDR: %w", entry, err)
		}

		nets = append(nets, n)
	}

	return nets, nil
}

// ensureBootstrapAdmin creates the first-run admin account (login
// bootstrapAdminLogin, a random password, forced to change it on first
// login) if and only if no account exists yet - so a freshly stood-up
// stack always has a way in without a manual seeding step, but restarting
// apiserver on an already-used database never re-creates or resets it.
//
// It returns the generated password ("" when it created nothing) and logs
// it once: that log line is the only place it ever appears, the same way
// Grafana and Jenkins hand out their initial admin password. It stops
// working the moment the admin changes it, which the API requires before
// anything else (see internal/api's requireAuth).
func ensureBootstrapAdmin(ctx context.Context, st *store.Store) (string, error) {
	count, err := st.CountUsers(ctx)
	if err != nil {
		return "", fmt.Errorf("counting users: %w", err)
	}

	if count > 0 {
		return "", nil
	}

	raw := make([]byte, bootstrapPasswordBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("generating bootstrap admin password: %w", err)
	}

	password := base64.RawURLEncoding.EncodeToString(raw)

	hash, err := auth.HashPassword(password)
	if err != nil {
		return "", fmt.Errorf("hashing bootstrap admin password: %w", err)
	}

	if _, err := st.CreateUser(ctx, bootstrapAdminLogin, hash, true); err != nil {
		return "", fmt.Errorf("creating bootstrap admin: %w", err)
	}

	slog.Warn("no users existed yet: created a bootstrap admin account; log in with this one-time password and change it",
		"login", bootstrapAdminLogin, "password", password)

	return password, nil
}

// runRetention calls prune (the store's PruneHistory with the configured
// policy) once at startup and then every interval, until ctx is
// cancelled. A failed run is logged and retried on
// the next tick: pruning is housekeeping and must never take the server
// down.
func runRetention(ctx context.Context, prune func(context.Context) (store.PruneResult, error), interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		res, err := prune(ctx)
		switch {
		case err != nil && ctx.Err() == nil:
			slog.Error("pruning old history", "error", err)
		case err == nil && res.Total() > 0:
			slog.Info("pruned old history",
				"login_attempts", res.LoginAttempts,
				"login_ban_events", res.LoginBanEvents,
				"expired_login_bans", res.ExpiredLoginBans,
				"finished_operations", res.FinishedOperations,
				"expired_sessions", res.ExpiredSessions,
				"audit_events", res.AuditEvents,
				"node_runs", res.NodeRuns)
		}

		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
