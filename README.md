![GitHub release (latest by date)](https://img.shields.io/github/v/release/ashokhin/am4bot)
![GitHub go.mod Go version](https://img.shields.io/github/go-mod/go-version/ashokhin/am4bot)
![GitHub issues](https://img.shields.io/github/issues/ashokhin/am4bot)
![Docker Pulls](https://img.shields.io/docker/pulls/ashokhin/am4bot)
![GitHub license](https://img.shields.io/github/license/ashokhin/am4bot)

🐳[Docker Hub](https://hub.docker.com/r/ashokhin/am4bot)

# Airline Manager Bot

Automated bot for managing your Airline Manager company.

It can automatically handle various tasks such as starting marketing campaigns,
scheduling departures, purchasing fuel and CO2, improving staff morale,
managing hubs, collecting company statistics, performing repairs, A-Checks,
and modifications.

The bot is designed to run periodically based on a [cron](https://en.wikipedia.org/wiki/Cron)-like schedule, allowing for
continuous management of your airline without manual intervention.

It uses a headless browser to interact with the Airline Manager web interface,
simulating user actions to perform the necessary tasks.

> [!NOTE]
>
> Want to host `ambot` for multiple people with a web UI instead of
> hand-edited `config.yaml` files? See
> [docs/multi-tenant-hosting.md](docs/multi-tenant-hosting.md) — a separate
> system built on top of this same bot, not needed for a single-account
> setup.

## How it works

Under the hood, the bot uses [Chromedp](https://github.com/chromedp/chromedp) to control a headless Chrome/Chromium browser.

It logs into the Airline Manager website using the provided credentials,
navigates through the web elements, and performs actions based on the configured options.

In parallel, it collects various statistics about the airline and alliance,
exposing them as [Prometheus](https://prometheus.io/docs/introduction/overview/) metrics for monitoring and analysis.

You can visualize these metrics using [Grafana](https://grafana.com/grafana/).

> [!WARNING]
>
> Since the bot interacts with the Airline Manager web interface,
> it is necessary to ensure that the game's layout and elements remain unchanged.
>
> For this purpose, you have to keep game settings as:
>
> 1. `Language`: English (Default)
>
> 2. `Icon Menu`: Enabled
>
> As it is shown on the screenshot below:

![Game settings](resources/Game_settings.png?raw=true "Game Settings Screenshot")

## Features

- Automatic start marketing companies (Available: `Airline reputation`, `Cargo reputation`, `Eco friendly`).
- Automatic aircraft departures.
- Automatic buy Fuel when price is low or fuel level is critical.
- Automatic buy CO2 when price is low or quota level is critical.
- Automatic staff morale improvement.
- Automatic hubs repair.
- Automatic catering purchase in hubs.
- Automatic company statistics collection.
- Automatic alliance statistics collection.
- Automatic aircraft repair.
- Automatic aircraft A-Check.
- Automatic aircraft modification.
- Automatic duty free rewards (Biweekly gift) claiming.
- Prometheus metrics support.

## Installation

1. Install Docker from [docker.com](https://www.docker.com/get-started)
2. Create `config.yaml` file based on [Configuration](#configuration) section. For example:

   ```bash
   mkdir -p /opt/ambot/conf
   nano /opt/ambot/conf/config.yaml
   ```

   Paste your configuration and save the file.
3. Run the bot:

   ```bash
   docker run --rm --name ambot --restart=on-failure --volume /opt/ambot/conf/config.yaml:/config.yaml ashokhin/am4bot:latest
   ```

   For collecting Prometheus metrics, you can expose port 9150 (default in the config option `prometheus_address`) from container to host:

   ```bash
   docker run --rm --name ambot --restart=on-failure --volume /opt/ambot/conf/config.yaml:/config.yaml -p 9150:9150 ashokhin/am4bot:latest
   ```

> [!NOTE]
>
> The bot exits the process (`os.Exit(1)`) after 5 consecutive failed runs in a row.
> Without a restart policy, the container would then stay stopped. `--restart=on-failure`
> makes Docker restart the container automatically whenever this happens.

4. (Optional) To run the bot as a [systemd service](https://www.freedesktop.org/software/systemd/man/latest/systemd.service.html), create a file `/etc/systemd/system/am4bot.service` with the following content:

   ```ini
   [Unit]
   Description=Airline Manager bot
   Documentation="https://github.com/ashokhin/am4bot"
   After=docker.service
   Requires=docker.service

   [Service]
   Type=simple
   Restart=always
   ExecStartPre=-/usr/bin/docker pull ashokhin/am4bot:latest
   ExecStart=/usr/bin/docker run --rm --name %n --restart=on-failure --volume /opt/ambot/conf/config.yaml:/config.yaml --publish 9150:9150 ashokhin/am4bot:latest

   [Install]
   WantedBy=multi-user.target
   ```

   Then enable and start the service:

   ```bash
   sudo systemctl daemon-reload
   sudo systemctl enable am4bot.service --now
   ```

### Command-line flags

The `ambot` binary also accepts CLI flags, which take priority over the equivalent `config.yaml`
option whenever both are set to a non-default value:

| Flag | Default | Description |
| ------ | --------- | ------------- |
| `--app.config`, `-c` | `config.yaml` | Path to the YAML configuration file. |
| `--web.listen-address` | `:9150` | Address to expose Prometheus metrics on. Overrides `prometheus_address` in the config. |
| `--web.telemetry-path` | `/metrics` | Path under which metrics are exposed. |
| `--log.level` | `info` | Logging level (`debug`, `info`, `warn`, `error`). Overrides `log_level` in the config. |
| `--log.format` | `logfmt` | Log output format (`logfmt`, `json`). |
| `--help`, `-h` | | Show help. |
| `--version` | | Show version information. |

## Configuration

### Available options

| Option | Type | Default | Description |
| -------- | ------ | --------- | ------------- |
| `url` | string | `"https://www.airlinemanager.com/"` | Airline Manager URL. |
| `username` | string | `""` | Username for login. |
| `password` | string | `""` | Password for login. |
| `log_level` | string | `"info"` | Logging level (debug, info, warn, error). |
| `budget_percent` | map of strings to int | see below | Percentage of budget to use for each category. |
| `budget_percent.fuel` | int | `70` | Percentage of budget for Fuel. |
| `budget_percent.maintenance` | int | `30` | Percentage of budget for Maintenance. |
| `budget_percent.marketing` | int | `70` | Percentage of budget for Marketing. |
| `good_price` | map of strings to int | see below | Good price thresholds for resources. |
| `good_price.fuel` | int | `500` | Good price for Fuel (per 1,000 Lbs). |
| `good_price.co2` | int | `120` | Good price for CO2 (per 1,000 Quotas). |
| `hubs_maintenance_limit` | int | `5` | Maximum number of hubs for maintenance (`repair lounge`, `buy catering`) per run. |
| `repair_lounges` | bool | `true` | Whether to repair lounges in hubs. |
| `buy_catering_if_missing` | bool | `true` | Whether to buy catering if missing in hubs. |
| `catering_duration_hours` | string | `"168"` | Catering duration in hours to set when buying catering. Possible values: `6`, `12`, `18`, `24`, `48`, `72`, `96`, `120`, `144`, `168` |
| `catering_amount_option` | string | `"20000"` | Catering amount option to select when buying catering. Possible values: `200`, `500`, `1000`, `2000`, `3000`, `4000`, `5000`, `10000`, `15000`, `20000`, `50000`, `100000`, `200000` |
| `aircraft_wear_percent` | string | `"80"` | Aircraft wear percentage to trigger bulk repair. Possible values: `10`, `20`, `30`, `40`, `50`, `60`, `70`, `80`, `90` |
| `aircraft_max_hours_to_check` | int | `24` | Max hours to next A-Check to trigger bulk A-Check. |
| `aircraft_modify_limit` | int | `3` | Max aircraft for modifications checks. |
| `fuel_critical_percent` | float | `20` | Fuel level percentage to trigger refuel. Even the price isn't good. |
| `alliance_ids` | list of strings | `[]` | List of alliance IDs to scan. |
| `cron_schedules` | list of strings | `["*/5 * * * *"]` | [Cron](https://en.wikipedia.org/wiki/Cron)-like schedules for services — at least one entry required. Each entry is a standard 5-field cron expression — the day-of-week field alone covers "different start time on weekdays vs. weekends", e.g. `["0 8 * * 1-5", "0 10 * * 0,6"]`. All entries share the same run; overlapping triggers never run concurrently — one already in progress makes a newly triggered run skip instead of racing the same Chrome session. |
| `cron_jitter_seconds` | int | `0` | Upper bound, in seconds, of a random delay applied after each trigger and before the run actually starts ("floating start"). Makes login/action timestamps less mechanically regular — helps avoid a suspiciously exact recurring timestamp in activity metrics. `0` disables it. |
| `services` | list of strings | `["company_stats",` `"staff_morale",` `"alliance_stats",` `"hubs",` `"claim_rewards",` `"buy_fuel",` `"depart",` `"marketing",` `"ac_maintenance"]` | List of services to run. Possible values: `company_stats`, `alliance_stats`, `staff_morale`, `hubs`, `claim_rewards`, `buy_fuel`, `depart`, `marketing`, `ac_maintenance`. |
| `timeout_seconds` | int | `180` | Timeout for full round in seconds. |
| `chrome_headless` | bool | `true` | Run browser in headless mode. |
| `chrome_debug` | bool | `false` | Enable detailed Chrome/Chromium debugging logs. |
| `chrome_stealth` | bool | `false` | When `chrome_headless: true`, runs headless inside a real Xvfb display rather than passing Chrome's own `--headless` flag, since a browser that never announces `--headless` at all is harder to fingerprint as automated. Requires `Xvfb`/`xauth` on `PATH` (already in the shipped Docker image). Leave `false` for local troubleshooting with a plain, easy-to-attach-to Chrome. |
| `prometheus_address` | string | `":9150"` | Address to expose Prometheus metrics. |

#### Example of `config.yaml` with the non-default options

```yaml
url: "https://www.airlinemanager.com/"
username: "your_email@example.com"
password: "YourPasswordHere"
log_level: "warn"
budget_percent:
  fuel: 75
  maintenance: 25
  marketing: 75
good_price:
  fuel: 550
  co2: 140
hubs_maintenance_limit: 3
repair_lounges: false
buy_catering_if_missing: false
catering_duration_hours: "24"
catering_amount_option: "5000"
aircraft_wear_percent: "70"
aircraft_max_hours_to_check: 48
aircraft_modify_limit: 5
fuel_critical_percent: 15
cron_schedules:
  - "0 8 * * 1-5"
  - "0 10 * * 0,6"
cron_jitter_seconds: 120
services:
  - "company_stats"
  - "alliance_stats"
  - "staff_morale"
  - "hubs"
  - "claim_rewards"
  - "buy_fuel"
  - "marketing"
  - "ac_maintenance"
  - "depart"
timeout_seconds: 240
# Not recommended to change this option
# on systems without GUI support
chrome_headless: true
chrome_debug: true
chrome_stealth: false
prometheus_address: ":9150"
```

#### Minimal configuration example

```yaml
username: "username@email.example"
password: "your_password_here"
```

#### Service descriptions

- `company_stats`: Collects and exposes company statistics as Prometheus metrics.
- `alliance_stats`: Collects and exposes alliance statistics as Prometheus metrics.
- `claim_rewards`: Claims available rewards from the "Bonus" -> "Biweekly gift" menu.
- `staff_morale`: Improves staff morale if below 100%.
- `hubs`: Manages hubs, including repairing lounges and buying catering if missing.
- `buy_fuel`: Buys fuel and CO2 based on good price thresholds and critical levels.
- `marketing`: Starts marketing campaigns based on budget percentage.
- `ac_maintenance`: Performs aircraft maintenance, A-Checks, and modifications based on configured thresholds.
- `depart`: Schedules departures for flights ready to depart.

> [!NOTE]
>
> Note that the order of services in the configuration matters.
> All services are executed sequentially in the order they are listed.
> If one fails (for example, an element didn't appear within 30 seconds), the page is
> refreshed and the remaining services still run. The run as a whole counts as failed
> (`up` is `0`), and `am4_service_consecutive_failures` shows which service it was.
>
> For every failure the bot saves a screenshot (`page.png`), the page (`page.html`) and the
> error (`error.txt`) to `am4bot/failures` in the user's cache directory, and keeps the last
> 10. To get them out of a container:
> `docker cp <container>:/home/ambot/.cache/am4bot/failures .`
> They show your game account, so look through them before you share them, for example in
> an issue. An `ambot` that belongs to a control plane also sends the screenshot there, for
> the node's owner and the admin.
>
> The first run begins as soon as the bot starts. The metrics endpoint already answers
> during it, but the bot's own metrics (`up` and `am4_*`) appear when that run ends.
> A value that the bot has not read yet, because the run failed or the service that reads
> it is not configured, is left out rather than published as `0`.

### Configuration hot-reload

The bot checks `config.yaml`'s modification time before every cron run and, if the file has
changed since the last run, reloads it automatically — no restart required. This applies to
all options in the [Available options](#available-options) table above.

## Prometheus Metrics

<details>
	<summary>Prometheus metrics example output</summary>

```text
# HELP am4_ac_fleet_size Company fleet size value.
# TYPE am4_ac_fleet_size gauge
am4_ac_fleet_size 154
# HELP am4_ac_hangar_capacity Company hangar capacity value.
# TYPE am4_ac_hangar_capacity gauge
am4_ac_hangar_capacity 170
# HELP am4_ac_routes Company routes number value.
# TYPE am4_ac_routes gauge
am4_ac_routes 154
# HELP am4_ac_status Aircraft status by type.
# TYPE am4_ac_status gauge
am4_ac_status{type="in_flight"} 146
am4_ac_status{type="pending_delivery"} 0
am4_ac_status{type="pending_maintenance"} 10
am4_ac_status{type="wo_route"} 0
# HELP am4_alliance_contributed_per_day Alliance contributed per day value.
# TYPE am4_alliance_contributed_per_day gauge
am4_alliance_contributed_per_day 30708
# HELP am4_alliance_contributed_total Alliance contributed total value.
# TYPE am4_alliance_contributed_total gauge
am4_alliance_contributed_total 1.979472e+06
# HELP am4_alliance_flights_total Alliance flights value.
# TYPE am4_alliance_flights_total gauge
am4_alliance_flights_total 11470
# HELP am4_alliance_member_contributed_per_day Alliance member contributed total value.
# TYPE am4_alliance_member_contributed_per_day gauge
am4_alliance_member_contributed_per_day{alliance_id="1",alliance_name="Grizzly Group",name="Airline1",uid="123456789"} 42085
am4_alliance_member_contributed_per_day{alliance_id="21",alliance_name="CODESHARE",name="Airline2_wo_IPO",uid="987654321"} 23064
am4_alliance_member_contributed_per_day{alliance_id="44",alliance_name="Alpha Vikings",name="Airline3",uid="1324576879"} 43212
am4_alliance_member_contributed_per_day{alliance_id="1",alliance_name="Grizzly Group",name="Airline4",uid="2413685780"} 31275
# HELP am4_alliance_member_contributed_total Alliance member contributed total value.
# TYPE am4_alliance_member_contributed_total gauge
am4_alliance_member_contributed_total{alliance_id="1",alliance_name="Grizzly Group",name="Airline1",uid="123456789"} 172087
am4_alliance_member_contributed_total{alliance_id="21",alliance_name="CODESHARE",name="Airline2_wo_IPO",uid="987654321"} 1.2627622e+07
am4_alliance_member_contributed_total{alliance_id="44",alliance_name="Alpha Vikings",name="Airline3",uid="1324576879"} 1.7309648e+07
am4_alliance_member_contributed_total{alliance_id="1",alliance_name="Grizzly Group",name="Airline4",uid="2413685780"} 1.436029e+06
# HELP am4_alliance_member_flights_total Alliance member flights value.
# TYPE am4_alliance_member_flights_total gauge
am4_alliance_member_flights_total{alliance_id="1",alliance_name="Grizzly Group",name="Airline1",uid="123456789"} 4472
am4_alliance_member_flights_total{alliance_id="21",alliance_name="CODESHARE",name="Airline2_wo_IPO",uid="987654321"} 116571
am4_alliance_member_flights_total{alliance_id="44",alliance_name="Alpha Vikings",name="Airline3",uid="1324576879"} 397505
am4_alliance_member_flights_total{alliance_id="1",alliance_name="Grizzly Group",name="Airline4",uid="2413685780"} 38655
# HELP am4_alliance_member_season_money Alliance member season money value.
# TYPE am4_alliance_member_season_money gauge
am4_alliance_member_season_money{alliance_id="1",alliance_name="Grizzly Group",name="Airline1",uid="123456789"} 1689
am4_alliance_member_season_money{alliance_id="21",alliance_name="CODESHARE",name="Airline2_wo_IPO",uid="987654321"} 552
am4_alliance_member_season_money{alliance_id="44",alliance_name="Alpha Vikings",name="Airline3",uid="1324576879"} 2531
am4_alliance_member_season_money{alliance_id="1",alliance_name="Grizzly Group",name="Airline4",uid="2413685780"} 1191
# HELP am4_alliance_member_share_price Share price for alliance member.
# TYPE am4_alliance_member_share_price gauge
am4_alliance_member_share_price{alliance_id="1",alliance_name="Grizzly Group",name="Airline1",uid="123456789"} 3503.13
am4_alliance_member_share_price{alliance_id="21",alliance_name="CODESHARE",name="Airline2_wo_IPO",uid="987654321"} -1
am4_alliance_member_share_price{alliance_id="44",alliance_name="Alpha Vikings",name="Airline3",uid="1324576879"} 19867.2
am4_alliance_member_share_price{alliance_id="1",alliance_name="Grizzly Group",name="Airline4",uid="2413685780"} 1912.08
# HELP am4_alliance_season_money Alliance season money value.
# TYPE am4_alliance_season_money gauge
am4_alliance_season_money 260
# HELP am4_build_info A metric with a constant '1' value labeled by version, revision, branch, goversion from which am4 was built, and the goos and goarch for the build.
# TYPE am4_build_info gauge
ambot_build_info{branch="tags/1.55",goarch="amd64",goos="linux",goversion="go1.25.5",revision="0dce3652fb3424b51bb481c084b1d0f5e394d74e",tags="unknown",version="1.55"} 1
# HELP am4_company_fuel_holding Fuel amount holding by fuel type.
# TYPE am4_company_fuel_holding gauge
am4_company_fuel_holding{type="co2"} 2.5868711e+07
am4_company_fuel_holding{type="fuel"} 2.0085064e+07
# HELP am4_company_fuel_limit Fuel amount limit by fuel type.
# TYPE am4_company_fuel_limit gauge
am4_company_fuel_limit{type="co2"} 2.85e+07
am4_company_fuel_limit{type="fuel"} 2.55e+07
# HELP am4_company_hubs Company hubs number value.
# TYPE am4_company_hubs gauge
am4_company_hubs 2
# HELP am4_company_money Company money by account type.
# TYPE am4_company_money gauge
am4_company_money{type="Airline account"} 3.030865737e+09
am4_company_money{type="Savings"} 1.102106418e+09
# HELP am4_company_rank Company rank value.
# TYPE am4_company_rank gauge
am4_company_rank 3051
# HELP am4_company_reputation Company reputation by company type.
# TYPE am4_company_reputation gauge
am4_company_reputation{type="airline"} 90
am4_company_reputation{type="cargo"} 88
# HELP am4_company_share_value Company share price value.
# TYPE am4_company_share_value gauge
am4_company_share_value 1547.3
# HELP am4_company_staff_salary Company staff salary by staff type.
# TYPE am4_company_staff_salary gauge
am4_company_staff_salary{type="crew"} 159
am4_company_staff_salary{type="engineers"} 264
am4_company_staff_salary{type="pilots"} 211
am4_company_staff_salary{type="technicians"} 236
# HELP am4_company_training_points Company training points value.
# TYPE am4_company_training_points gauge
am4_company_training_points 0
# HELP am4_duration_seconds Duration of execution in seconds.
# TYPE am4_duration_seconds gauge
am4_duration_seconds 76.877199534
# HELP am4_hub_stats_total Company hub info by hub name and stat type.
# TYPE am4_hub_stats_total gauge
am4_hub_stats_total{name="BRAZIL, BRASÍLIA",type="arrivals"} 4513
am4_hub_stats_total{name="BRAZIL, BRASÍLIA",type="departures"} 5951
am4_hub_stats_total{name="BRAZIL, BRASÍLIA",type="paxArrived"} 1.397119e+06
am4_hub_stats_total{name="BRAZIL, BRASÍLIA",type="paxDeparted"} 1.920807e+06
am4_hub_stats_total{name="UNITED STATES, NEW YORK JFK",type="arrivals"} 16269
am4_hub_stats_total{name="UNITED STATES, NEW YORK JFK",type="departures"} 16389
am4_hub_stats_total{name="UNITED STATES, NEW YORK JFK",type="paxArrived"} 3.759363e+06
am4_hub_stats_total{name="UNITED STATES, NEW YORK JFK",type="paxDeparted"} 3.825323e+06
# HELP am4_last_run_timestamp_seconds Unix timestamp of the last completed run.
# TYPE am4_last_run_timestamp_seconds gauge
am4_last_run_timestamp_seconds 1.7304912e+09
# HELP am4_market_fuel_price Fuel amount price by fuel type.
# TYPE am4_market_fuel_price gauge
am4_market_fuel_price{type="co2"} 151
am4_market_fuel_price{type="fuel"} 1713
# HELP am4_marketing_company_duration_seconds Marketing company duration in seconds by company type.
# TYPE am4_marketing_company_duration_seconds gauge
am4_marketing_company_duration_seconds{type="Airline reputation"} 70886
am4_marketing_company_duration_seconds{type="Cargo reputation"} 70528
am4_marketing_company_duration_seconds{type="Eco friendly"} 21092
# HELP am4_service_consecutive_failures Number of runs in a row in which the service failed, 0 if the last one succeeded.
# TYPE am4_service_consecutive_failures gauge
am4_service_consecutive_failures{service="buy_fuel"} 0
am4_service_consecutive_failures{service="depart"} 0
am4_service_consecutive_failures{service="hubs"} 2
am4_service_consecutive_failures{service="sign_in"} 0
# HELP am4_stats_cargo_transported_total Cargo transported by type.
# TYPE am4_stats_cargo_transported_total gauge
am4_stats_cargo_transported_total{type="heavy"} 6.35925e+08
am4_stats_cargo_transported_total{type="large"} 6.36211e+08
# HELP am4_flights_departed_total Aircraft this node's own depart service has dispatched, counted locally (not read from a game page).
# TYPE am4_flights_departed_total counter
am4_flights_departed_total 41
# HELP am4_stats_flights_operated_total Company flights operated value.
# TYPE am4_stats_flights_operated_total gauge
am4_stats_flights_operated_total 82737
# HELP am4_stats_passengers_transported_total Passengers transported by type.
# TYPE am4_stats_passengers_transported_total gauge
am4_stats_passengers_transported_total{type="business"} 4.010239e+06
am4_stats_passengers_transported_total{type="economy"} 1.528383e+07
am4_stats_passengers_transported_total{type="first"} 2.27574e+06
```

</details>

## Grafana Dashboard

You can use the following [Grafana dashboard](https://grafana.com/grafana/dashboards/24308-airline-manager/) to visualize the Prometheus metrics collected by the bot.

![Grafana dashboard](resources/Grafana_dashboard.png?raw=true "Grafana Dashboard Screenshot")

## Development

```bash
make vet lint test  # go vet, golangci-lint, unit tests with the race detector
```

Integration tests exercise the control plane against a real Postgres. They
live behind the `integration` build tag and read the scratch database's DSN
from `TEST_DATABASE_URL`. Every test drops and recreates that database's
`public` schema, so never point it at a database you care about:

```bash
docker run -d --rm --name am4bot-testpg -e POSTGRES_PASSWORD=test \
  -e POSTGRES_DB=test -p 127.0.0.1:55432:5432 postgres:17-alpine

TEST_DATABASE_URL='postgres://postgres:test@127.0.0.1:55432/test?sslmode=disable' \
  make test-integration

docker stop am4bot-testpg
```

The target tests only the packages that have integration tests, and runs
with `-p 1`: every package resets the same database, so packages must not run
in parallel against it. The `integration` tag also makes password hashing
cheap to keep the tests fast, so never ship a binary built with it.

The bot's browser tests drive a headless Chrome against local stand-in
pages in `internal/bot/testdata/`. They find `google-chrome` or `chromium`
on `PATH`, or the binary `AM4BOT_TEST_CHROME` names, and are skipped when
there is none.

The web UI lives in [`web/`](web/README.md): `npm ci`, then `npm run lint`
and `npm run build` (which type-checks first).

## Known Issues

- During the maintenance operations, the "Modification" function chooses only the last `N` aircraft from the list of aircraft eligible for modification,
  where `N` is the `aircraft_modify_limit` configuration option. The aircraft are sorted by registration number, with the numbers inside it compared as numbers (`A-9` comes before `A-10`). Make sure that your fleet's registration numbers are assigned in a way that lets the bot select the desired aircraft for modification.

## License

This project is licensed under the MIT License - see the [LICENSE](LICENSE) file for details.

## Maintainer

GitHub: [@ashokhin](https://github.com/ashokhin)
