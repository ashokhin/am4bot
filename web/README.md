# am4bot control-plane frontend

React + TypeScript SPA for the multi-tenant control plane (`cmd/apiserver`).
Two locales ship today: English (default/fallback) and Russian — see
`src/i18n/`.

In production this SPA is built and embedded directly into the `apiserver`
binary (`go:embed`, see `internal/webui/embed.go` and
`Dockerfile.controlplane`) — there is no separate frontend container or
`web/Dockerfile` anymore. `npm run dev` below (proxying to a standalone
`apiserver`) remains the normal way to iterate on the UI locally without
rebuilding the Go binary each time.

## Development

```bash
npm install
npm run dev
```

By default the dev server proxies `/api/*` to `http://localhost:8080`
(apiserver's default port). Point it elsewhere with:

```bash
VITE_API_PROXY_TARGET=http://localhost:8090 npm run dev
```

## Build

```bash
npm run build   # type-checks (tsc -b) then builds dist/
npm run lint    # oxlint
```

## End-to-end smoke test

`e2e-smoke.mjs` drives the real UI with Playwright's Chromium against a real
`apiserver` and Postgres, not mocks. It walks through the whole product:
the bootstrap admin's forced password change, user and node management,
the VPN catalog, admin password reset (and the forced change after it),
self-service password change, adding a passkey and signing in with it,
and deleting a user. CI's `E2E` job runs it on every push against a fresh
apiserver with the UI embedded, exactly as the release image serves it.

To run it locally, start apiserver on an **empty** database (it creates
the bootstrap admin and logs its one-time password) and the dev server
proxying to it, then:

```bash
npx playwright install chromium   # once
E2E_ADMIN_PASSWORD=<password from apiserver's log> npm run e2e:smoke
```

`E2E_BASE_URL` (default `http://localhost:5173`) points it elsewhere;
passkeys need apiserver's `--web.public-origin` to equal it.
`E2E_CHROMIUM` uses an existing Chromium binary instead of Playwright's
own. The script changes passwords and creates data, so a second run needs
an empty database again.
