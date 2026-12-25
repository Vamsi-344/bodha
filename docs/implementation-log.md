# Implementation log

## Foundation — in progress

- Starting state: an empty workspace with a contributor guide; no Git repository or application code.
- Copied the provided product specification and build prompt into `docs/` as reference material.
- Added a preliminary, strictly decoded catalog and tests for malformed entries, references and prerequisite cycles. Four original DSA and Go catalog entries are included; these are metadata, not complete lessons or executable exercises.
- The catalog currently uses a single JSON document to make the initial validator independently runnable without third-party dependencies. The specification calls for versioned YAML manifests, content hashes and immutable catalog records; these remain required before catalog seeding and production use.
- Local tools observed: Go 1.27.4, Node 26.15.0 and npm 11.21.3. Docker client cannot access its daemon under the current sandbox. Registry DNS is unavailable in the sandbox; an approved elevated read of the npm registry succeeded. No cloud resources or provider credits were used.
- Context7 documentation was consulted for Next.js App Router, Gin, and Sarvam chat; chat endpoint and model match the prompt. Speech contracts still need a focused documentation check and contract tests. No live Sarvam requests were made.

### Verification

- `cd backend && go test ./...` — passed catalog unit tests.
- `cd backend && go run ./cmd/catalogcheck ../content/catalog.json` — passed, four entries.
- Database integration, frontend, auth, paths, provider contracts and runtime tests have not been implemented or run.

### Next milestone work

Complete Day 1: implement strict YAML manifests and persistence, PostgreSQL migrations and owner-scoped invite authentication, catalog/path APIs and the Next.js dashboard, plus Sarvam contract fixtures. Obtain a usable disposable PostgreSQL instance for integration tests. Live provider smoke requires credentials and explicit authorization to spend credits. The separate runner, terminal and Kubernetes must remain unavailable until their later security gates are met.

## Day 1 continuation — 25 December 2026

- Added a local PostgreSQL schema, one-time invitation CLI, Argon2id password hashes, expiring/revocable opaque sessions, CSRF and origin checks, and owner-scoped paths. A disposable database integration test covers invite reuse, origin/CSRF rejection, cross-user reads and logout revocation.
- Added a Next.js/Tailwind frontend for invite registration, login, a curated catalog, a three-question diagnostic, path creation and path viewing. A local browser check registered a test account and created/opened a path.
- Added server-only Sarvam client contracts and HTTP fixture tests. With explicit authorization and a key from the ignored local `.env`, one minimal chat, one 1.47-second English transcription and one English TTS call all succeeded. This proves only those smoke calls; multilingual quality, real mentor context, limits, usage accounting and browser voice remain unverified/unimplemented.
- `go test ./...` passed, including the opt-in PostgreSQL integration suite; `go vet ./...` passed. The Next.js Webpack build passed and lint passed after a React effect fix. `npm audit` reported zero vulnerabilities after updating Next.js. Turbopack could not bind a local port in this environment; the documented Webpack fallback is used.
- Created public GitHub repository `Vamsi-344/bodha`. No cloud database or deployment was created. The local Docker database is for development only.
- Remaining Day 1 gaps: versioned YAML manifests and persisted catalog hashes; full diagnostic-driven personalization; fuller lessons; robust versioned migration tooling; broader auth/expiry and provider failure tests; API request IDs and production deployment hardening. The Sarvam client is not exposed to the frontend, and per-user/global budget enforcement is not implemented. Do not expose this app publicly in its current state.
- Remaining later milestones: actual restricted lab runtime, terminal/editor, authoritative grading, evidence and recommendations, voice UI and optional gated Kubernetes. No claim that the five-day product is complete.

## Day 1 verification follow-up

- Submitted the Sarvam leaderboard update for `sethuvamsikrishna@gmail.com` with the public repository and the three products actually exercised. The site confirmed receipt and says the update awaits review. This is not the final submission.
- GitHub verified the initial SSH-signed commit as Vamsi Krishna Sethu (`sethuvamsikrishna@gmail.com`).
- Replaced the preliminary JSON catalog with strict YAML, expanded the four original lesson summaries, and added duplicate/unknown field coverage. Catalog version hashes and immutable database catalog records still need implementation.
- Added atomic session rotation on login and integration coverage for invalid credentials, rotation and expiration; added malformed-response and canceled-request provider tests. The disposable PostgreSQL integration suite and `go vet ./...` pass.
- Vercel and Supabase account inspection found no existing Bodha project. No cloud deployment or database was provisioned. A production-capable architecture, full path personalization, operational provider limits and the remaining features noted above are still required.

## Blueprint checkpoint and catalog persistence

- Submitted Checkpoint 1 (The Blueprint) with the Learn a New Skill track, the project description, Discord username supplied for the form, and a rough sketch of the **planned** workspace. Tally confirmed receipt. Public reposting was set to No; the sketch was not posted to Discord.
- Added version-tracked PostgreSQL migrations and catalog snapshots with SHA-256 hashes. API startup refuses to alter an existing version or continue if a path references missing catalog content. Paths read their pinned content from PostgreSQL; authors must increment versions when changing a lesson.
- Verified migration up, repeated up, down and re-apply on the disposable `bodha_test` database, and safely baselined the earlier local development schema. The test suite checks that changing an existing catalog version is rejected.
- Remaining Day 1 limitations: catalog manifests are currently one YAML file rather than the complete authored challenge/lab schema; diagnostic responses are stored but do not yet personalize ordering; the Sarvam client is not yet connected to the mentor UI or protected by usage budgets. The lab runner and later milestones remain unavailable.

## Diagnostic path selection

- A missed diagnostic answer now adds a domain-specific foundations review before the main lessons; prerequisite order remains enforced. The path explains why the review was included. This is initial diagnostic routing, not practical competency evidence or mastery.
