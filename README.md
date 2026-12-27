# Bodha

Bodha is an early-stage, invite-only technical learning platform for the Sarvam Year-End Hackathon. It aims to connect catalog-grounded lessons, practical exercises, deterministic assessment and multilingual mentoring. The [product specification](docs/Bodha_Project_Specification.md) describes the full plan.

## Current status

The Day 1 foundation includes invite registration, password authentication, PostgreSQL-backed sessions and learning paths, a short diagnostic, and a Next.js catalog and dashboard. A Go Sarvam client has offline contract tests; minimal live chat, speech-to-text and text-to-speech smoke calls succeeded with an authorized account. The mentor UI, budgets, speech duration checks and provider endpoints are not yet connected to the app.

The lesson workspace is available for reading and navigation. Browser labs and terminals, deterministic grading, evidence-based recommendations and Kubernetes are **not available**. An experimental rootless runner adapter has been tested separately on a disposable Linux VM; its provisioning API and browser admission remain disabled. The strict YAML catalog contains short original lessons, not complete exercises. The diagnostic adds a curated review lesson when a learner misses a question; later adaptation from practical evidence remains unimplemented. This is local development software, not a production or public-compute deployment.

## Run locally

Requirements: Go 1.25+, Node.js, npm and Docker Compose. The included database has a fixed password and binds to localhost; use it only for local development. Never put real secrets in Git.

```sh
docker compose up -d --wait db
cd backend
export DATABASE_URL='postgres://bodha:local-dev-only@127.0.0.1:55432/bodha?sslmode=disable'
export APP_ENV=development APP_ORIGIN=http://localhost:3000
go run ./cmd/migrate up
go run ./cmd/invite       # copy this one-time, 24-hour invite locally
go run ./cmd/api
```

In another terminal:

```sh
cd web
npm ci
npm run dev
```

Visit `http://localhost:3000`, register with the invite and create a learning path. Repeat `go run ./cmd/invite` for each account. Migrations are version tracked; `go run ./cmd/migrate up` can be repeated. `go run ./cmd/migrate down` rolls back the latest migration and may delete data. If upgrading the original untracked local foundation, inspect its schema first and run `go run ./cmd/migrate baseline` once before `up`. Stop services with `docker compose down`; this retains the database volume.

## Host an invite-only preview

Create a Render Blueprint from `render.yaml`. It configures the Go API, a dedicated Bodha PostgreSQL database, and the intended frontend origin. The API image applies migrations on startup. Generate each test invite with `go run ./cmd/invite` from `backend/` using the hosted database connection string in a local environment variable. Render’s free PostgreSQL instance expires after 30 days, so use it for temporary preview data only.

Import `web/` as the Vercel project root. Set `BODHA_API_ORIGIN` to the Render service’s HTTPS origin, then connect `bodha.vamsisethu.com` using the DNS record Vercel provides. The browser uses same-origin API routes so invite authentication and session cookies work through the frontend domain. This preview supports registration and learning paths. Running labs requires a separate dedicated rootless host and successful browser security verification.

When the service has no shell, generate a random invite locally and set `BODHA_PREVIEW_INVITE_SHA256` on the API service to the hex SHA-256 digest of the invite, without a trailing newline. Share the original invite with the tester. The next API start creates the invitation for 24 hours. Restarts never reissue it or extend its expiry.

## Checks

```sh
cd backend && go test ./... && go vet ./...
cd ../web && npm ci && npm run lint && npm run build
```

The HTTP integration test is opt-in and destroys the Bodha tables in a database named `bodha_test`. Create it with `docker compose exec -T db createdb -U bodha bodha_test`, then set `BODHA_TEST_DATABASE_URL=postgres://bodha:local-dev-only@127.0.0.1:55432/bodha_test?sslmode=disable` before `go test ./...`. Contract tests use local fixtures and do not consume credits. The explicit `cmd/sarvam-smoke` program makes paid calls; run it only with authorization, a server-side `SARVAM_API_KEY`, and a short WAV sample. Never place the key in frontend code or a container used for learner exercises.

See [implementation progress](docs/implementation-log.md) for verified results and remaining work, and [runner testing](docs/runner-testing.md) for the isolated-host test procedure. The private runner passed an authenticated API lifecycle on real containers. Browser provisioning and terminal connection worked in a disposable test, and the full browser editor and terminal lifecycle still needs verification before learner execution can be enabled.
