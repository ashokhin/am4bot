# Multi-tenant hosting

This document covers the **hosted control plane** - a separate system from
the standalone `ambot` binary the rest of this repo's [README](../README.md)
describes. It lets one operator (the admin) host isolated `ambot` instances
for multiple users, each fully separated from the others, with a web UI
instead of hand-edited `config.yaml` files.

If you just want to run `ambot` for your own single account, you don't need
any of this - see the main [README](../README.md) instead.

## Architecture

```mermaid
flowchart TD
    browser["Browser"] -->|"HTTPS <br/>UI + /api/*"| pub["apiserver: public listener <br/>--web.listen-address"]
    subgraph apiserver["apiserver process"]
        pub["public listener <br/>UI (embedded SPA) + /api/* <br/>owns auth + the REST API"]
        int["internal listener <br/>/internal/* only <br/>--internal.listen-address"]
    end
    apiserver <-->|"users, nodes, <br/>VPN regions"| postgres[("Postgres")]
    apiserver -.->|"writes to <br/>node_operations"| queue{{"node_operations <br/>queue (in Postgres)"}}
    queue -.->|"polled by"| orchestrator["orchestrator <br/>the only process with<br/>Docker socket access"]
    orchestrator -->|"renders + runs <br/>docker compose"| node1["ambot container <br/>(node 1)"]
    orchestrator --> node2["ambot container <br/>(node 2)"]
    orchestrator --> nodeN["ambot container <br/>(node N)"]
    orchestrator -.->|"provisioning calls"| int
    node1 -.->|"fetches its own config"| int
```

apiserver and orchestrator **never call each other directly for provisioning
decisions** - the `node_operations` table in Postgres is the only channel
between them for that; they do still talk over HTTP for the internal
endpoints above (a deliberate, separate security boundary - see below).

- **`apiserver`** (`cmd/apiserver`) is the only process the browser talks to,
  and the only process that serves the UI - there is no separate frontend
  container. It owns Postgres, authentication, and the REST API. It has **no
  Docker access at all** - a compromise here can't turn into arbitrary
  command execution on the host. It runs **two independent `http.Server`s in
  one process**: a **public** listener (`--web.listen-address`, the embedded
  React SPA plus every `/api/*` route - what your reverse proxy points at)
  and an **internal** listener (`--internal.listen-address`, `/internal/*`
  only - used by ambot containers to fetch their own config, and by
  orchestrator to provision nodes). These stay on separate ports
  deliberately: both internal endpoints hand back decrypted secrets
  (game/VPN passwords), and the internal listener's port simply never being
  reachable from outside your own infrastructure is a second, independent
  layer of defense beyond the bearer-token auth those endpoints already
  require - see [Configuration reference](#configuration-reference) and the
  production compose example's own "Network shape" comment.
- **`orchestrator`** (`cmd/orchestrator`) is the only process with Docker
  access (its own user is in the `docker` group). It polls a `node_operations`
  job queue in Postgres - `apiserver` writes to that queue, `orchestrator`
  reads it. For each pending job it renders `docker-compose.yml` + env files
  for that one node and runs `docker compose` against the **host's** Docker
  daemon (via a bind-mounted socket); it also calls apiserver's internal
  listener directly to fetch a node's decrypted provisioning details.
- **`ambot`** (the same binary the standalone README describes) runs once per
  node, each in its own container, each with its own isolated Chrome profile
  and its own Prometheus metrics port. A hosted node's `ambot` doesn't read a
  local `config.yaml` - see [Config delivery](#config-delivery-and-hot-reload)
  below.

Container names include a suffix of the owning user's uuid
(`ambot-node-<id>-u<last 6 hex chars of their uuid>`) so `docker ps` shows at
a glance whose node is whose, without printing the full uuid on every line.

## Roles

There are exactly two roles. There is **no signup flow, ever** - every
account is created by the admin, out of band, by hand - except the very
first one: `apiserver` auto-creates a bootstrap admin (login `admin`, a
random one-time password printed once in its log) the moment it starts
against a database with no users at all (`ensureBootstrapAdmin`,
`cmd/apiserver/main.go`), so a freshly stood-up stack always has a way in
without any manual seeding step. It's a no-op on every later restart, and
the account is forced through the same `must_change_password` flow as any
other - see below.

`must_change_password` is enforced by the API itself, not just the UI:
until the password is changed, the account can only read `/api/me` and
call `PUT /api/me/password`. Changing a password always requires the
current one.

Sessions are server-side (the `sessions` table; the session cookie's JWT
carries the session id). Logging out ends that session; a password change
ends every other session of the account; an admin password reset,
disabling or deleting an account ends all of them. Settings lists the
browsers a user is signed in on, and lets them end any single session
(`GET /api/me/sessions`, `DELETE /api/me/sessions/{id}`). Adding a passkey
requires either a sign-in within the last 5 minutes or the account
password. Repeated failed logins ban a login only from the IP the failures
came from, so nobody can lock another user out by guessing at their
login.

State-changing API requests from another site are refused (Go's
`http.CrossOriginProtection`, checking the browser's `Sec-Fetch-Site` and
`Origin` headers), on top of the session cookie's `SameSite=Lax`. When
`--web.public-origin` is set, that origin is trusted explicitly, so a
reverse proxy that rewrites the `Host` header keeps working.

Every change made through the API (creating or disabling users, editing
nodes, password changes, VPN and Prometheus settings...) is written to
apiserver's log as an `audit` line and kept in the `audit_events` table,
which admins can read on the **Audit log** page.

### Admin

- Creates/disables/deletes user accounts, resets a user's password (never
  their own this way - resetting always re-flags `must_change_password`,
  which would force the admin back through the change-password screen
  right after setting their own new password; both the endpoint and the
  UI refuse it, pointing at Settings' self-service change instead).
- Curates the shared VPN provider account and its catalog of exit regions
  (see [VPN model](#vpn-model)) - the admin is the only one who ever enters
  that provider's credentials.
- Sets the Prometheus instance URL apiserver proxies metric queries to.
- Can view (read-only) every user's nodes and metrics, with exactly one
  write exception: a "Diagnostics" control on a node's admin detail page
  lets them set that node's `log_level` (debug/info/warn/error) - for
  debugging a misbehaving node without needing any other access to it. A
  regular user never sees this field.
- Has **no nodes of their own** - an admin account can't create/enable/
  configure a node (enforced server-side, `requireNonAdminUser` middleware).
- Still has their own login/password (change it, `must_change_password`
  applies the same way) and display name, via the same Settings page.

### User

- Gets **two nodes automatically** at account creation, named `player` and
  `maintenance`, both **disabled** and both **undeletable** (only
  disable-able) - see [Nodes](#nodes).
- Configures and enables/disables their own nodes: game login/password, an
  ordered list of `ambot` services (reorder/duplicate freely - e.g. buy fuel
  twice, once at each end of a run), a friendly cron-schedule builder, and a
  per-node IANA timezone.
- Optionally picks one VPN exit region for their whole account (applies to
  every one of their nodes uniformly, not chosen per node).
- Sees metrics for their own nodes only - the server always injects
  `{user_uuid="<their own uuid>"}` into every Prometheus query; there is no
  client-suppliable PromQL.
- Has no visibility into any other user's nodes, metrics, or account.

## Authentication and the password model

- Login is a plain string the admin picks (`users.login`) - **not an email
  address**, there's nothing to verify it against.
- Session: a JWT in an httpOnly cookie (`internal/auth`), `Secure` by default
  (disable only for local plain-HTTP dev, see the compose examples).
- **Every password an admin sets (account creation, or a reset for a locked
  -out user) is treated as temporary.** `users.must_change_password` starts
  `TRUE` in both cases and the frontend forces a change-password screen
  before letting that user do anything else. A self-service password change
  (from that forced screen, or later from Settings) clears the flag. This is
  intentionally the *only* server-side check - the endpoint requires no
  current-password proof, since the session cookie itself is already proof
  of identity, and re-asking for a password the caller just typed at login
  (or already knows) is pure friction for this deployment's scale (a
  handful of trusted users, not the general public).

### Passkeys

An additional, optional sign-in method alongside the login password - a user
can register one or more WebAuthn passkeys (`internal/api/passkey_handlers.go`,
`internal/store/passkeys.go`) and later sign in with either. The password
always keeps working; passkeys never replace it.

- After every successful login, a user with no passkey yet who hasn't
  dismissed the prompt sees an "Add a passkey?" modal. Skipping without
  checking "don't show again" re-asks after 10 more successful logins;
  checking it disables the prompt for that account permanently. Either
  choice can be revisited any time from Settings.
- Settings lets a user add or remove passkeys at any point, independent of
  the prompt - several per account, each independently deletable.
- The login page's "Sign in with a passkey" button is discoverable/
  usernameless: no login is typed first, the authenticator itself tells the
  server who's signing in.
- Requires `--web.public-origin`/`PUBLIC_ORIGIN` to be set (the deployment's
  externally-reachable scheme+host, no path) - the WebAuthn Relying Party ID
  is derived from it, and it's deliberately not inferred from a request's
  `Host` header for the same reason `--web.trusted-proxies` isn't inferred
  either (a forged header shouldn't be able to bind a credential to the
  wrong origin). Leaving it unset simply disables every passkey endpoint;
  nothing else is affected.
- Works on a `*.ddns.net`-style dynamic hostname with no purchased domain
  needed - each such subdomain is its own isolated entry in the browser's
  Public Suffix List, so it already gets its own Relying Party ID.

### Login hardening

The IP-based mechanisms below key on the client's address, so `apiserver` must
see the *real* one. Behind a reverse proxy it doesn't by default: every
connection arrives from the proxy (or, with Docker's published ports, from the
Docker network's gateway address), so login activity would show that one
address for everyone, and a single client tripping an IP ban would lock **all**
users out for its duration. Set `--web.trusted-proxies`/`TRUSTED_PROXIES` to
the address your proxy connects from (for a proxy on the Docker host that is
typically the compose network's gateway - `docker network inspect
<project>_default`; pin the network's `subnet` in compose so it doesn't change
on recreation) and make sure the proxy sets `X-Forwarded-For`. Only then is that
header honored, and only the entries your own proxies wrote are believed, so a
client can't choose its own address by sending the header itself.

`POST /api/auth/login` is rate-limited by THREE deliberately separate
mechanisms (see `internal/api/login_guard.go`), each catching a different
attack shape and never triggering the other two on its own:

- **Password guessing** (many wrong passwords against ONE login): counts
  consecutive failures against that login from one IP, and bans that login
  FROM THAT IP after 5. It stays usable from every other address, so knowing
  somebody's login isn't enough to lock them out. This is also exactly what
  happens when a real person just mistypes their own password repeatedly.
- **Login guessing** (one IP trying many DIFFERENT logins): counts the
  number of DISTINCT logins that have failed from one IP, and bans the IP
  once that count reaches 5. Repeatedly failing the SAME login from one IP
  never grows this past 1 - an earlier version banned by a raw IP failure
  count instead, which meant one person testing their own wrong password
  banned their own IP too, with no other admin account reachable to lift
  it.
- **Sustained hammering of a small, fixed set of known logins** (e.g.
  alternating between "admin" and one other known login, back and
  forth, never a third): the login-guessing check above never fires
  (never more than a couple of distinct logins), and each login
  self-throttles individually at 5. A separate raw counter - every
  failure from an IP, repeats included, no distinct-login dedup - bans the
  IP once it crosses 10 (2× the per-login threshold, not an arbitrary
  number: alternating between exactly 2 known logins hits both of their
  own 5-failure caps at almost the same moment, for 10 total failures
  right then - this is exactly the point the IP itself should also stop
  being able to try a 3rd account immediately after).

All three produce `429 Too Many Requests` with `Retry-After`.

Every attempt (success or failure) is logged and recorded in Postgres
(`login_attempts`), and every ban created/lifted is recorded in
`login_ban_events`. Unlike `login_bans`, which only holds currently-active
bans, both keep their rows for `--retention.login-history-days` (90 days by
default, `0` keeps them forever).

An admin sees a locked account's ban (reason, banned/unban time) and the
last 10 login attempts (success and failure, with IP + User-Agent) right
on that user's detail page, and can lift the ban early ("Unlock") - this
also lifts any ban on the IP of that account's last failed attempt, in
case a mixed incident (e.g. a shared office IP) happened to trip both
independently. A user sees their own last 10 login attempts the same way
on their Settings page (`GET /api/me/login-activity`).

The client's address is the direct peer's (`r.RemoteAddr`) unless that peer is
listed in `--web.trusted-proxies`; only then is `X-Forwarded-For` believed, as
described at the top of this section. Without the setting, an IP ban behind a
reverse proxy bans everyone behind that proxy.

## Audit logging

Every mutating request (create/update/delete/disable/reset - never a plain
GET/LIST) is logged as a single structured `slog` line via
`internal/api/audit.go`'s `audit` helper, with a fixed field schema so
these lines are easy to grep/filter, or ingest into something like
Elasticsearch/Loki, without parsing free-text messages:

```text
msg=audit actor_role=admin|user actor_login=<login> actor_uuid=<uuid> action=<verb> target=<id>
```

- `actor_role`/`actor_login`/`actor_uuid` identify the CALLER (from the
  session's own JWT claims), always - even for an admin action taken on
  someone else's account. `actor_login` is cached on the JWT itself
  (`auth.Claims.Login`) specifically so this costs no extra database
  query per audited request; safe to cache because there is no
  rename-login endpoint anywhere in this codebase.
- `action` is a short, fixed, snake_case verb, e.g. `disable_user`,
  `create_node`, `set_vpn_provider_credentials`.
- `target` identifies WHAT the action was taken on - a user UUID, a
  numeric node ID (as a string), or empty for something with no ID of
  its own (e.g. the one singleton VPN provider account). It is never who
  did it - that's always the actor fields, even when an admin acts on
  another user's account.

Covers every mutating handler across users, nodes, VPN regions/provider
credentials, and Prometheus settings - both admin actions and a regular
user's own self-service actions (e.g. `change_own_password`,
`set_my_vpn_region`), not just admin ones.

## Nodes

A node is one `ambot` instance / one Docker container. Fields you'd expect:
name, game login/password, an ordered service list, one or more cron
schedules + a jitter, a timeout, and a timezone (interprets every one of
that node's cron schedules - one zone per node, not per schedule entry).

The form shows the shortest gap between two triggers of the schedule (`GET
/api/schedule-check`) and warns when the jitter and the timeout together are
longer than that: a run that is due while another is still going on is skipped.
It is only a warning, such a node can be saved.

A node **cannot be enabled** until it has real game credentials, at least
one cron schedule, and a timezone (`store.ErrNodeNotReady`) - this is why
every new user's two nodes start disabled: configure first, then flip it on.
The node edit form has its own enable/disable switch right in the header,
so "finish configuring, then turn it on" is one Save instead of a trip
back to the node list. Deleting a node (except the two defaults, which can
only be disabled) tears down its container via the same `node_operations`
queue.

Each cron schedule entry supports any combination of days of the week,
plus either "every N minutes" or one or more specific hour/minute
combinations (`CronScheduleEditor` cross-multiplies the hour and minute
lists - hours `[6, 12]` × minutes `[20, 50]` fires at 6:20, 6:50, 12:20,
and 12:50) - covers real cron patterns like
`20,50 6,12 * * 1,3,5` without anyone needing to know cron syntax. An
entry outside that shape (hand-written, or a minute not on the editor's
5-minute grid) falls back to a raw, still-editable cron text field.

The game URL (`https://www.airlinemanager.com/`) is fixed - every node uses
the same one, there's no per-node field for it in the UI.

### Advanced settings

Everything else `internal/config.Config` supports (budget percentages,
good-price thresholds, hub/aircraft maintenance limits, catering options,
alliance IDs to scan - see the main README's Configuration table) lives in
a node's "Advanced settings" section on the node form, backed by
`nodes.extra_config` (JSONB - `config.Config`'s own defaults, then
`extra_config` overlaid on top; see `internal_handlers.go`). Each field is
disabled unless a service that actually reads it is currently selected
(e.g. the fuel-purchasing fields need `buy_fuel` on) - a hint next to every
field, shown on click, names exactly which service(s) use it. Two
maintenance-budget fields are shared: `hubs` and `ac_maintenance` both draw
from `budget_percent.maintenance`, so that one field is enabled by either.

`log_level` is deliberately **not** in that section - a regular user never
sees or sets it, only an admin can (`PUT /api/admin/nodes/{id}/log-level`,
from the node's admin detail page's "Diagnostics" card) - the one write an
admin can make to a node they don't own, for dialing in debug/error logging
on a misbehaving node without needing any other access to it.

### Config delivery and hot-reload

A hosted node's `ambot` container never gets game credentials via its own
environment. Instead, at startup (`--config-api-url`/`--node-id`
/`--node-token`, or the `CONFIG_API_URL`/`NODE_ID`/`NODE_TOKEN` env vars —
see `cmd/ambot/main.go`) it fetches its config from apiserver's internal,
bearer-token-authenticated endpoint (`GET /internal/nodes/{id}/config`), and
**re-fetches it at the start of every scheduled cron run**
(`ReloadConfigIfChanged`, comparing raw bytes). Updating a node's
credentials/schedule/services in the UI does **not** need - and does not
trigger - a container restart: the already-running process picks the change
up on its own next tick. `orchestrator`'s `docker compose up -d` after an
update is a near no-op for this reason (nothing in the container's own
environment changes on an update); it exists mainly to actually create the
container the first time a node is enabled, or restart it after a stop.

### Run history

After every run a hosted `ambot` reports it to `POST
/internal/nodes/{id}/runs`, with the same bearer token it fetches its config
with: when it started, how long it took, which services failed and why, and
which ones it never got to (a run that hit its timeout, or didn't get past
signing in). The owner sees the list at the bottom of the node's page, an admin
on the read-only node page. Both also see how the newest run went, and how long
ago, in their lists of nodes. A report that can't be delivered is only logged; it
never affects the run. Standalone installs report nothing.

A run that was due while the previous one was still going on doesn't take place.
It is listed too, as skipped, and doesn't count for the notifications below.

A failure comes with a screenshot of what the game showed at that moment, if it
could be taken. `ambot` sends it after the report, to `PUT
/internal/nodes/{id}/runs/screenshots/{service}`, as a JPEG of at most 1 MiB. It
shows the player's account, so only the node's owner and admins can open it. The
newest 50 of a node are kept, and none for longer than
`--retention.screenshots-days`.

Runs are kept for `--retention.runs-days`.

"Run now" above the list starts a run of an enabled node outside its schedule:
apiserver queues a `run` operation, and orchestrator sends the node's `ambot` a
`SIGUSR1`. A run that is already going on is not repeated. A standalone `ambot`
on Linux or macOS reacts to `SIGUSR1` in the same way.

### Telegram notifications

Optional twice over: the deployment has to have a bot, and each user has to
connect their own Telegram. Nobody is notified, or asked for a contact, without
that.

To offer it, create a bot by writing `/newbot` to
[@BotFather](https://t.me/BotFather) and give apiserver the token as
`TELEGRAM_BOT_TOKEN`. The bot must not have a webhook or another program
reading its messages. A "Telegram notifications" card then appears in every
user's Settings: it hands out a one-time link, and pressing Start in the chat it
opens completes the connection. Disconnecting works from the same card, by
sending `/stop`, or by blocking the bot.

The owner of a node gets a message when:

- a service failed 3 runs in a row;
- the bot couldn't sign in to the game 2 runs in a row (one failure is usually
  a slow page);
- either of them works again.

This is worked out from the [run history](#run-history), so a node that doesn't
run at all sends nothing: watch for that in Prometheus. With `PUBLIC_ORIGIN`
set, the message links to the node's page. Messages contain the node's name and
the error text, never any credentials. apiserver connects to Telegram itself
(through `HTTPS_PROXY`, if set); nothing has to be reachable from outside.

### Updating the ambot image

Publishing a new `ambot` image does **not** update nodes that are already
running: each node keeps the container it was started with, and nothing
about a new image on the registry prompts `orchestrator` to do anything.
A node only picks up a newer image the next time it is reconciled (any
edit, enable or disable of that node), because its compose file uses
`pull_policy: always` by default (`--ambot-pull-policy`/`AMBOT_PULL_POLICY`).

To roll a new image out to every node at once, an admin uses **Update all
nodes** on the *All nodes* page (`POST /api/admin/nodes/update-all`).
`orchestrator` then takes the **enabled** nodes one at a time: it runs
`docker compose up -d` on a node, which re-pulls the image and recreates the
container only if the image actually changed, waits for the container to become
healthy, and only then goes on to the next. If a node doesn't get there within
`--healthy-timeout`, the update stops: that node goes back to the image it was
healthy with before, the ones after it keep theirs, and the page shows which
node it was and why. Fix the cause and start the update again. "Healthy" means the bot has started
and serves its metrics; whether it can still play shows in the
[run history](#run-history). Notes:

- The Chrome profile, and with it the game session, lives in the node's own
  `chrome-profile` volume, so a recreated container doesn't sign in again.
  Deleting the node deletes the volume.
- A node that is mid-run when its container is recreated has that run
  interrupted; it starts again at its next scheduled trigger.
- A node that went back keeps to its old image, also when it is edited, until an
  update of it succeeds. Until then that image is tagged
  `am4bot-previous/ambot:node-<id>` (and `am4bot-previous/vpn:node-<id>`), so
  that a clean-up of unused images doesn't take it. A node that wasn't healthy
  before the update has nothing to go back to and is left as it is.
- Disabled nodes are skipped (their containers are stopped). They pick up
  the new image the next time they are enabled.
- The *All nodes* page shows the server's version and each node's, as its
  `ambot` named it when it last fetched its config (at every run), and marks
  the nodes that differ from the server.
- Other changes to nodes are still carried out while an update is going on.
- If `AMBOT_PULL_POLICY` is `never` or `missing`, nothing is re-pulled and
  this does not update anything.
- The action is recorded in the audit log as `update_all_nodes`, with the
  number of nodes.

## VPN model

Exactly **one** VPN provider account exists, admin-configured once
(`vpn_provider_credentials`, a singleton row). The admin also curates a
catalog of exit regions under that one account (`vpn_regions` - just an
`.ovpn` file per region). Each user picks **one region for their whole
account**, applied to every one of their nodes uniformly - never a per-node
choice. Deleting a region a user has picked silently falls them back to no
VPN (`ON DELETE SET NULL`), it never blocks the delete or errors.

A user can only pick a region once the provider account is configured
(`PUT /api/me/vpn-region` answers `409` until then); clearing the region is
always allowed. This matters because a node whose user has a region can't be
provisioned without those credentials: every reconcile of it fails with a
`500` until an admin sets them, so edits to the node stop being applied. If
that happens, configure the provider account and then run **Update all
nodes** to re-queue the failed reconciles.

## Metrics

`ambot` already exposes Prometheus metrics on its own (see the main
[README](../README.md)); the hosted setup adds per-user isolation on top:

1. Each node's container publishes `/metrics` on a unique host port
   (`nodes.prometheus_port`).
2. `orchestrator` regenerates a Prometheus `file_sd_config` targets file
   after every processed job (`--prometheus-sd-file`/`PROMETHEUS_SD_FILE`,
   optional), tagging each node's scrape target with `user_uuid`/`node_id`
   labels. **This is standard Prometheus `file_sd` behavior - those labels
   get attached automatically at scrape time, no `relabel_configs` needed.**
3. `apiserver`'s `GET /api/metrics` runs a fixed, hardcoded list of PromQL
   queries against the admin-configured Prometheus URL, always with a
   server-injected `{user_uuid="<caller's own uuid>"}` selector - the
   client supplies no PromQL of its own, which is what makes the
   server-side label injection safe.

### Dashboard widgets: delta and balance-over-time

Beyond the scalar stat tiles above (each gauge's current, all-time value —
e.g. `am4_stats_flights_operated_total` is a since-account-creation total,
not "how active recently"), the dashboard has two more widgets, both
period-selectable (`1h`/`6h`/`12h`/`24h`/`3d`/`7d`/`14d`/`30d`):

- **`GET /api/metrics/delta?period=<period>`** - "how much changed over
  this window", currently just `am4_flights_departed_total`: a real
  Counter this node's own depart service increments locally (see
  `internal/bot/depart.go`), **not**
  `am4_stats_flights_operated_total` (the whole airline account's
  lifetime flights, read off a game page - identical across every node
  logged into the same account regardless of which services that node
  runs, which made an early version of this widget show a nonzero
  "flights dispatched" delta on a node that never runs depart at all,
  simply because another node on the same account did). Computed with
  PromQL's `increase(metric[period])`, not by subtracting the value
  `period` ago: the counter restarts from zero whenever a node's container
  is recreated (an image update, a config change), and a subtraction
  across such a restart goes negative - `increase()` treats the drop as a
  reset and counts from zero again, so restarts inside the window don't
  matter. A node with less history than the selected period (a new
  metric, a young node) needs no special handling: Prometheus doesn't
  stretch a series across a window it doesn't cover, so the result is the
  gain over the history that exists, and the response marks it with a
  `since` timestamp, which the UI shows as "`since <time>`" so it isn't
  mistaken for the whole period. That figure undercounts by whatever
  happened before the first scrape.
- **`GET /api/metrics/balance?period=<period>`** - a line chart of the
  company's `am4_company_money{type="Airline account"}` balance over the
  window, via `/api/v1/query_range` at a period-appropriate step (5m for
  24h, up to 4h for 30d - enough points for a smooth line without asking
  Prometheus or the browser to push thousands of them).

Both have `GET /api/admin/metrics/delta` / `GET /api/admin/metrics/balance`
admin counterparts (`user_uuid` query parameter, same as
`/api/admin/metrics`) and the same server-injected `user_uuid` safety
property as the scalar endpoint above - see `internal/api/metrics_handlers.go`.

**That internal Prometheus also loads alert rules** from
`prometheus/alerts.yml` (`rule_files` in `prometheus.yml`) - no
Alertmanager is bundled, so these just show up as firing alerts on its
own `/alerts` page (`http://localhost:9091/alerts` from the dev stack)
rather than actually notifying anyone; wire up Alertmanager yourself, or
federate them into your main Prometheus (below) if it already has one.
Three rules cover the nodes: `AmbotExporterDown` (a node's container/exporter
unreachable for 5+ minutes), `AmbotServiceFailing` (one service, or
`sign_in`, failed in three or more runs in a row, from
`am4_service_consecutive_failures{service}`; the *Metrics* page lists such
services on the node's card) and `AmbotMissedSchedule` (the node's own
cron schedule says a run was due a while ago and it hasn't happened —
computed from `am4_next_scheduled_run_timestamp_seconds`, which
`cmd/ambot` sets via the same cron library that does the actual
scheduling, so this is correct for any schedule shape, not just simple
fixed intervals; the random start delay is counted in, however long).

**Both compose examples bundle their own internal-only Prometheus**
(`prometheus/prometheus.yml`, the `prometheus` service) scraping every
node via the `file_sd` targets file `orchestrator` maintains - nothing to
configure beyond pointing apiserver at it once the stack is up:
`/admin/prometheus` → `http://prometheus:9090`. This exists so hosted
nodes' noisy, per-run series never has to share your org's main/external
Prometheus (if you have one) - **later, federate from this internal
instance into that one** for long-term history/alerting, rather than
pointing external scrapers at individual nodes directly:

```yaml
# On your MAIN Prometheus, pulling a rollup from the internal one above.
scrape_configs:
  - job_name: am4bot-federate
    honor_labels: true
    metrics_path: /federate
    params:
      match[]:
        - '{__name__=~"am4_.+"}'
    static_configs:
      - targets: ["<host running the am4bot stack>:9091"]  # only if you
        # published the internal Prometheus's port - see the compose
        # examples' own comments, off by default.
```

**`prometheus/alerts-federated.yml`** in this repo has the alert rules
from below, rewritten for that federated setup (point your external
Prometheus's `rule_files` at a copy of it) - not loaded by anything in
this repo's own compose files, since there's no external Prometheus here
to load it into. `up`-based detection (is a node's exporter even
reachable) doesn't federate under the `match[]` selector above by
default; that file's own comments explain the federation-safe
alternative it uses instead, and how to widen `match[]` if you want the
per-node version too.

If you'd rather point your own existing Prometheus directly at hosted
nodes instead of using the bundled one, that still works - it just needs
the same `file_sd_configs` job pointing at wherever you mount
`--prometheus-sd-file`'s output:

```yaml
scrape_configs:
  - job_name: am4bot-nodes
    file_sd_configs:
      - files:
          - /path/to/prometheus-sd/targets.json
        refresh_interval: 30s
```

### Control-plane metrics

apiserver serves its own metrics at `/metrics` on the **internal**
listener (`:8081`), never the public one, and the bundled Prometheus
scrapes it as the `am4bot-controlplane` job:

| Metric | Meaning |
| --- | --- |
| `am4bot_controlplane_node_operations{status}` | Node operations per status (finished ones within the retention window). |
| `am4bot_controlplane_oldest_pending_operation_age_seconds` | Age of the oldest pending operation; keeps growing when no orchestrator drains the queue. |
| `am4bot_controlplane_orchestrator_last_seen_age_seconds` | How long ago the orchestrator last said it was alive (it does every 15 seconds). Missing if it never has. |
| `am4bot_controlplane_logins_total{method,result}` | Sign-ins by `password`/`passkey` and `success`/`failure`/`banned`. |
| `am4bot_controlplane_active_login_bans{key_type}` | Login bans in force. |
| `am4bot_controlplane_users{state}`, `am4bot_controlplane_nodes{state}` | Accounts and nodes by state. |
| `am4bot_controlplane_stats_scrape_success` | `0` when the database-backed gauges above could not be read. |

Plus the usual `go_*` and `process_*` metrics. `prometheus/alerts.yml`
fires `Am4botControlPlaneDown`, `Am4botOperationQueueStuck` (oldest
pending operation over 10 minutes), `Am4botOrchestratorDown` (not seen
for over 5 minutes) and
`Am4botControlPlaneDatabaseUnreadable` from these.

## Health and readiness checks

`apiserver` exposes two unauthenticated endpoints on its **public**
listener (not `/internal/*` - see [Architecture](#architecture)):

- **`GET /healthz`** - liveness only: confirms the process is up and
  serving requests at all. Never touches the database or any other
  dependency, so it stays `200` even while Postgres is unreachable —
  that distinction is exactly what `/readyz` is for.
- **`GET /readyz`** - readiness: actually pings Postgres
  (`store.Ping`, a 3-second timeout so a hung database fails the probe
  fast rather than tying it up). Returns `200 {"status":"ok"}` when the
  database answers, `503 {"status":"unavailable","error":"..."}`
  otherwise.

"Unauthenticated on its public listener" doesn't mean "meant for the
public internet" - you shouldn't route these paths through your public
reverse proxy, so in practice they're only ever reached by
infrastructure on the same
host/network: a reverse proxy's own backend healthcheck, or `docker
compose`'s own `healthcheck:` on the `apiserver` service (see the
production compose example). They reveal nothing sensitive either way
(a boolean-ish "database reachable or not"), but treat them as
operator-facing, not user-facing.

Always at `/healthz`/`/readyz`, never under `WEB_ROUTE_PREFIX` (see
[Configuration reference](#configuration-reference) below) even when
that's set - they're registered ahead of the route-prefix stripping, on
purpose: infrastructure expects a fixed, well-known health path that
doesn't move depending on whatever path the UI happens to be mounted
under. If your `healthcheck:`/reverse-proxy backend check was written
before you set `WEB_ROUTE_PREFIX`, it doesn't need to change - it should
still point at bare `/healthz`/`/readyz`, not the prefixed path.

`orchestrator` listens on no port. While its loop is moving and the database
answers, it records a heartbeat every 15 seconds: in the database, which is how
the admin's *All nodes* page and the metric above know whether it is running,
and by touching `--alive-file`, whose age the compose example's `healthcheck:`
looks at. One job may take as long as `--operation-timeout` without counting as
stuck.

## Configuration reference

### `apiserver`

| Flag | Env var | Required | Default | Description |
| --- | --- | --- | --- | --- |
| `--web.listen-address` | | | `:8080` | Address the PUBLIC listener (UI + `/api/*`) listens on - what your reverse proxy points at. |
| `--internal.listen-address` | `INTERNAL_LISTEN_ADDRESS` | | `:8081` | Address the INTERNAL listener (`/internal/*`, used by ambot containers and orchestrator) listens on. A deliberately separate port from `--web.listen-address` - never point a public reverse proxy at it, see [Architecture](#architecture). |
| `--web.route-prefix` | `WEB_ROUTE_PREFIX` | | (none) | Mounts the PUBLIC listener (UI + `/api/*`) under this path instead of `/` - e.g. `/app`, so a reverse proxy can serve this UI and something else (Prometheus at `/prometheus`, say) on the same port/domain with no path-rewriting rules, the same route-prefix idea Prometheus/Grafana themselves offer. Must start with `/` and not end with one. Never affects the INTERNAL listener. |
| `--web.trusted-proxies` | `TRUSTED_PROXIES` | | (none) | Comma-separated IPs/CIDRs of the reverse proxies allowed to report a request's real client address via `X-Forwarded-For`. Only a connection whose direct peer is in this list has that header honored; for anyone else it is ignored (it is trivially forgeable), and empty trusts nothing. Without it, behind a reverse proxy every request appears to come from the proxy's own address - see [Login hardening](#login-hardening). |
| `--web.public-origin` | `PUBLIC_ORIGIN` | | (none) | This deployment's externally-reachable origin (scheme + host, e.g. `https://example.com`; a trailing slash or path is ignored), required for passkey sign-in - see [Passkeys](#passkeys). Empty disables passkey endpoints entirely. |
| `--database-url` | `DATABASE_URL` | yes | | Postgres connection string. |
| `--secrets-master-key` | `SECRETS_MASTER_KEY` | yes | | Base64 AES-256 key encrypting node/VPN secrets at rest. **Losing it is unrecoverable data loss - see [Secrets and key management](#secrets-and-key-management) before generating one.** |
| `--jwt-signing-key` | `JWT_SIGNING_KEY` | yes | | Base64 key (≥32 bytes) signing session tokens. `openssl rand -base64 64` recommended. |
| `--cookie-secure` | | | `true` | Mark the session cookie `Secure` (HTTPS-only). Disable (`--no-cookie-secure`) only for local plain-HTTP dev. |
| `--orchestrator-token` | `ORCHESTRATOR_TOKEN` | yes | | Shared secret `orchestrator` authenticates its provisioning requests with - must match orchestrator's own `--orchestrator-token`. |
| `--target-host` | `TARGET_HOSTS` | yes | | Repeatable. A host label new nodes may be assigned to (round-robin by node id). Purely informational today - see [Known limitations](#known-limitations). |
| `--prometheus-port-range-start` | | | `9200` | Start of the port range allocated to nodes' Prometheus endpoints. |
| `--prometheus-port-range-end` | | | `9299` | End (inclusive) of that range. |
| `--retention.login-history-days` | `RETENTION_LOGIN_HISTORY_DAYS` | | `90` | Days to keep sign-in history (login attempts, past bans) shown on the admin's user page. Checked hourly; `0` keeps it forever. Expired bans and sessions are always deleted. |
| `--retention.operations-days` | `RETENTION_OPERATIONS_DAYS` | | `30` | Days to keep finished (succeeded or failed) node operations. Pending and running ones are the orchestrator's queue and are never deleted. `0` keeps them forever. |
| `--retention.audit-days` | `RETENTION_AUDIT_DAYS` | | `365` | Days to keep the audit log (every change made through the API: who, what, on what, from which IP), shown on the admin's Audit log page. `0` keeps it forever. |
| `--telegram.bot-token` | `TELEGRAM_BOT_TOKEN` | | *(empty)* | Token of the Telegram bot users can opt in to notifications from, see [Telegram notifications](#telegram-notifications). Empty turns the feature off. |
| `--telegram.api-url` | `TELEGRAM_API_URL` | | `https://api.telegram.org` | Bot API server, for those who run their own. |
| `--retention.runs-days` | `RETENTION_RUNS_DAYS` | | `30` | Days to keep each node's run history. `0` keeps it forever. |
| `--retention.screenshots-days` | `RETENTION_SCREENSHOTS_DAYS` | | `7` | Days to keep the screenshots of failures shown in the run history. `0` keeps them as long as the run. |

### `orchestrator`

| Flag | Env var | Required | Default | Description |
| --- | --- | --- | --- | --- |
| `--database-url` | `DATABASE_URL` | yes | | Same Postgres as apiserver. |
| `--api-base-url` | `API_BASE_URL` | yes | | apiserver's own INTERNAL listener base URL (e.g. `http://apiserver:8081`) - reached from orchestrator's own container. Not the public listener's port - `/internal/*` only lives on the internal one. |
| `--orchestrator-token` | `ORCHESTRATOR_TOKEN` | yes | | Must match apiserver's. |
| `--compose-dir` | `COMPOSE_DIR` | yes | | Directory to render each node's compose files under (one subdirectory per node) - must be an absolute path identical on the host and inside this container (see the compose examples' own comments on why). |
| `--ambot-image` | `AMBOT_IMAGE` | | `ashokhin/am4bot:latest` | Image every node's `ambot` container runs. |
| `--ambot-pull-policy` | `AMBOT_PULL_POLICY` | | `always` | `docker compose` `pull_policy` for that image - `always` in production, `missing`/`never` for a local-only dev build. |
| `--ambot-config-api-url` | `AMBOT_CONFIG_API_URL` | yes | | URL **inside each node's own container** that reaches apiserver's internal config endpoint - usually different from `--api-base-url` (a separate compose network per node; see the compose examples). |
| `--ambot-memory-limit` | `AMBOT_MEMORY_LIMIT` | | `2g` | Memory each node's `ambot` container may use, in `docker compose` format. If Chrome grows past it, the kernel ends Chrome in that container and the run fails, rather than the whole host running out of memory. Empty means no limit. |
| `--vpn-image` | `VPN_IMAGE` | | `qmcgaw/gluetun:v3` | Image every node's VPN container runs (only for users with a VPN region). Pinned to gluetun's major version tag so an upstream breaking release doesn't reach running nodes unannounced. Shares `--ambot-pull-policy`. |
| `--poll-interval` | | | `10s` | How long to wait between queue polls when there was nothing to do. |
| `--batch-size` | | | `5` | Max operations claimed per poll. |
| `--operation-timeout` | `OPERATION_TIMEOUT` | | `10m` | Upper bound on one queued job (a `docker compose` run, image pull included); a job that takes longer is aborted and recorded as failed. A job still marked running after twice this long (its orchestrator process crashed or was killed) goes back to the queue, up to 3 claims in total; after that it is marked failed so a job that keeps killing the orchestrator can't loop forever. A job interrupted by a normal shutdown goes back to the queue immediately. |
| `--alive-file` | `ALIVE_FILE` | | `/tmp/orchestrator-alive` | File touched every 15 seconds while the process works and reaches the database, for the container's health check. Empty means none. |
| `--healthy-timeout` | `HEALTHY_TIMEOUT` | | `3m` | How long an update of all nodes waits for one node to become healthy before it stops there. Has to fit into `--operation-timeout` together with pulling the image. |
| `--prometheus-sd-file` | `PROMETHEUS_SD_FILE` | | unset (disabled) | Path to regenerate a Prometheus `file_sd_config` targets file at after every processed job - see [Metrics](#metrics). |

### `ambot`, hosted mode

Three flags, all-or-nothing together, layered on top of the flags the main
[README](../README.md#command-line-flags) already documents:

| Flag | Env var | Description |
| --- | --- | --- |
| `--config-api-url` | `CONFIG_API_URL` | Base URL of apiserver's internal config endpoint. If set (with the two below), config is fetched from there instead of `--app.config`. |
| `--node-id` | `NODE_ID` | This node's id in the control plane. |
| `--node-token` | `NODE_TOKEN` | Bearer token authenticating as `--node-id`. Prefer the env var over the flag so it doesn't show up in `ps`. |

Standalone/OSS users leave all three unset - nothing about the file-based
path changes.

## Secrets and key management

Two long-lived keys, both generated once per deployment and handed to
`apiserver` as environment variables (`SECRETS_MASTER_KEY`,
`JWT_SIGNING_KEY`) - treat both like production secrets (a real secrets
manager, or at minimum somewhere backed up independently of the database),
never committed, never left sitting only in a `.env.multi-tenant` file on
the one machine running the stack. They are NOT interchangeable in what
happens if you lose one:

- **`SECRETS_MASTER_KEY` (AES-256, encrypts every node's game password and
  every user's VPN credentials at rest) - losing it is permanent, total
  data loss for every secret it protects.** There is no recovery path, no
  "reset" - the ciphertext sitting in Postgres becomes permanently
  unreadable the moment the key that encrypted it is gone. This is by
  design (see `internal/secrets`'s own package doc comment): there's no
  user-facing "unlock" step, since `ambot` needs to read credentials on
  its own, unattended, on a schedule - which is also exactly why this key
  deserves the same care as a disk-encryption key, not a password you
  can just reset. **Back it up somewhere that survives losing the host
  this stack runs on** (this project's persistent Postgres VOLUME lives
  on that same host and is no substitute for a real backup either - see
  the note on database backups below). To
  change it deliberately, see [Replacing the master
  key](#replacing-the-master-key); just putting another value into the
  environment has the *same* effect as losing the old one.
- **`JWT_SIGNING_KEY` (HMAC, signs session cookies) - losing or rotating
  it is a MUCH smaller event**: every currently-issued session becomes
  invalid at once (everyone gets logged out and has to sign back in), but
  nothing else is lost - no stored data depends on it. Safe to rotate
  deliberately (e.g. if you suspect it leaked) with no lasting downside
  beyond that one inconvenience.

Generate either the same way - `openssl rand -base64 32` for
`SECRETS_MASTER_KEY` (exactly 32 bytes/AES-256, see
`internal/secrets.KeySize`) or `openssl rand -base64 64` for
`JWT_SIGNING_KEY` (32+ bytes accepted, 64 is what
`internal/auth.GenerateSigningKey` itself produces) - or use the Go
helpers this project ships specifically for this,
`internal/secrets.GenerateKey()` and `internal/auth.GenerateSigningKey()`
respectively, if you'd rather generate one from inside a throwaway Go
program than shell out to `openssl`. Both produce base64 strings in
exactly the shape these flags/env vars expect either way.

### Replacing the master key

For when `SECRETS_MASTER_KEY` may have leaked. The control-plane image carries
`rotatekey`, which re-encrypts every stored secret with a new key in one
transaction: either all of them change or none does. Nodes keep running and
keep their tokens; only the UI is away for a minute.

```sh
# 1. a database dump and the old key, in case anything goes wrong
docker compose --env-file .env.multi-tenant exec -T postgres pg_dump -U am4bot am4bot > before-rotation.sql

# 2. the new key; save it where the old one is backed up
export NEW_SECRETS_MASTER_KEY=$(openssl rand -base64 32)

# 3. nothing else may use the database meanwhile, rotatekey checks that
docker compose --env-file .env.multi-tenant stop apiserver orchestrator
docker compose --env-file .env.multi-tenant run --rm --no-deps \
  -e NEW_SECRETS_MASTER_KEY --entrypoint rotatekey apiserver

# 4. put the new key into SECRETS_MASTER_KEY in .env.multi-tenant, then
docker compose --env-file .env.multi-tenant up -d
```

Delete the dump afterwards: together with the old key it still gives the
passwords away. A leaked key also means the passwords themselves should be
changed, if whoever has it could have seen the database.

This project's dev compose stack (`docker-compose.dev.yml`) doesn't need
any of this caution - its Postgres is tmpfs, wiped on every `down`
(no `-v` even required), so nothing encrypted with a dev
`SECRETS_MASTER_KEY` ever needs to survive past that stack's own
lifetime. This section is about the **production** compose example only.

**Database backups, briefly, since it's the other half of "don't lose
your data":** this doc doesn't prescribe a specific backup tool/schedule
for the Postgres volume (`docker-compose.multi-tenant.yml.example`'s
`am4bot-postgres-data` volume) - that's a deployment-environment choice
this project deliberately doesn't make for you, same as the
container-registry/CI question in [Running it](#running-it) below. Just
note that a Postgres backup WITHOUT `SECRETS_MASTER_KEY` backed up
alongside it is not actually a usable backup for this project - restoring
the database from one with the wrong (or no) key produces a fully
populated `nodes`/`vpn_provider_credentials` table full of ciphertext
nothing can decrypt.

## Security headers

`apiserver` sets a small, fixed set of response headers on every request
(`internal/api/security_headers.go`), applied uniformly - no per-route
opt-out:

- `Content-Security-Policy` - strict: `default-src 'self'`, `script-src
  'self'` (no `'unsafe-inline'`/nonce carve-out needed - the one piece of
  per-request dynamic data the SPA used to need inline script for, the
  route-prefix base path, is delivered via a `<meta>` tag instead
  specifically so this could stay strict, see `static.go`'s
  `rewriteIndexHTML`), `style-src 'self' 'unsafe-inline'` (Radix UI sets
  inline `style=""` attributes at runtime for dynamic positioning - an
  inline style attribute can't execute script, so this is a much smaller
  concession than allowing inline script would be), `img-src 'self'
  data:`, `font-src 'self'`, `connect-src 'self'` (every `fetch()` this
  app makes is to its own `/api/*`), `frame-ancestors 'none'`,
  `object-src 'none'`, `base-uri 'self'`, `form-action 'self'`. Written
  against an actual audit of the compiled `web/dist` bundle - nothing
  external at all (no CDN, no Google Fonts, no analytics, no third-party
  script of any kind) - re-audit before adding any new frontend
  dependency that might load something external.
- `X-Content-Type-Options: nosniff`, `X-Frame-Options: DENY`,
  `Referrer-Policy: no-referrer` - standard, low-cost hardening.
- `Permissions-Policy: geolocation=(), camera=(), microphone=(), payment=()`
  - this app never asks the browser for any of these; denying them
    outright also denies them to a compromised/embedded page.

Deliberately NOT set here: HSTS. That belongs at the TLS-terminating
reverse proxy you put in front of apiserver's PUBLIC listener (see
[Deploying for real](#deploying-for-real)) - apiserver itself may be
plain HTTP behind it.

## Running it

Two committed reference compose files, both `*.yml.example` - copy the one
you want and fill in secrets (never commit the filled-in copy):

- **`docker-compose.multi-tenant.dev.yml.example`** - local/throwaway:
  ephemeral tmpfs Postgres, plain-HTTP cookies, and an optional build-only
  target for a local `ambot` image (only needed if the published
  `ashokhin/am4bot:latest` tag doesn't yet contain whatever `cmd/ambot`
  change you're testing).
- **`docker-compose.multi-tenant.yml.example`** - reference production
  shape: a persistent Postgres volume, `Secure` cookies, `restart:
  unless-stopped`, and only apiserver's PUBLIC listener reachable from
  outside the host - its INTERNAL listener is published bound to the
  docker0 bridge gateway address (`172.17.0.1:8081:8081` by default, not
  `0.0.0.0` and, deliberately, not `127.0.0.1` either - see that port's
  own comment in the compose file for why loopback-only would silently
  break `host.docker.internal` for every node). Each file's own header has
  the full quick-start.

`apiserver` and `orchestrator` are the same image, `Dockerfile.controlplane`,
different entrypoints (that build also compiles the React frontend and
embeds it into the `apiserver` binary, see [Architecture](#architecture)).
The dev file builds it from source locally, same as it does for `ambot`.
The production file instead pulls the published
`ashokhin/am4bot-controlplane` image from Docker Hub by default (built and
pushed on every tagged release, alongside `ashokhin/am4bot` itself - see
`.github/workflows/docker-image.yaml`) - set `CONTROLPLANE_IMAGE` in
`.env.multi-tenant` to point at your own registry instead if you'd rather
build/host it yourself.

### Deploying for real

1. Put a reverse proxy (HAProxy, nginx, Caddy, ...) in front of apiserver's
   PUBLIC listener only, terminating TLS. Never route your public proxy at
   apiserver's INTERNAL listener/port - its endpoints are
   bearer-token-authenticated, not session-authenticated, and are on a
   deliberately separate port precisely so a reverse-proxy misconfiguration
   can't accidentally expose them.
2. Point `COMPOSE_NODES_DIR` at a directory that is only yours: every node's
   compose file lives there and holds that node's token. The nodes' Chrome
   profiles are Docker volumes, so watch the disk space of Docker's own data
   directory instead.
3. Log in as `admin` with the one-time password `apiserver` logs on its
   first start against an empty database (`docker compose logs apiserver |
   grep bootstrap`). It forces a password change before anything else.
   Nothing to seed by hand.
4. Point `/admin/prometheus` at the bundled Prometheus
   (`http://prometheus:9090`) - see [Metrics](#metrics) for the federation
   story if you also run a main/external instance.

## Known limitations

- **Multi-host provisioning doesn't exist yet.** `nodes.target_host` and
  `--target-host` are schema/flag-level groundwork for it, but
  `orchestrator` only ever talks to its own local Docker socket today.
