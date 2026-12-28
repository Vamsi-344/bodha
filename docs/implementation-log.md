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

## Day 2 — runner and learning workspace in progress

- iximiuz Labs was connected with playground-only access after explicit approval. A disposable free-tier Ubuntu 24.04 Docker playground was created for testing. Its rootful Docker socket was not used for learner workloads; a separate non-sudo `bodha-runner` account was configured with rootless Docker, cgroup v2 and delegated CPU, memory and PID controllers.
- A real constrained container probe passed: non-root user, dropped capabilities, seccomp, no-new-privileges, no engine socket, no external network, CPU/memory/PID controls, read-only root filesystem, and a 128 MiB bounded workspace. The image is pinned by digest and is never pulled in response to a learner request.
- On that VM, `cmd/sandboxcheck` successfully provisioned a real sandbox, read and edited its starter file, opened a real PTY, tested input/output, resize and reconnect, destroyed it, provisioned a fresh generation, verified the starter was restored, and destroyed that generation. A separate operator-only Unix-socket test exercised the earlier protocol and cleanup. No managed test containers remained after checks.
- Added a PostgreSQL migration for owner-scoped lab sessions, idempotent reservation records, capacity constraints and leaseable jobs. Integration tests cover ownership, replay/conflict, capacity and stale/recovered leases. These primitives are **not wired to a live worker**.
- Added a private Unix-socket runner service with strict request validation and a rootless canary. Its readiness and provisioning endpoints deliberately return 503 until lifecycle enforcement is complete. The public API likewise returns `LAB_UNAVAILABLE`; no browser session or terminal is simulated.
- Added a usable, responsive lesson workspace: learners can open and navigate lessons from their saved paths. Browser execution is visibly unavailable.
- Remaining Day 2 gates: independent hard/idle expiry and orphan reconciliation; durable job worker, reset/stop races and retry handling; race-safe allowlisted workspace reads/writes with revisions; authenticated one-use terminal tickets and WSS bridge; Monaco/xterm integration; browser lifecycle and negative security tests. The PTY adapter is tested directly, not through a browser. Do not enable learner execution until these gates pass.

### Day 2 continuation — terminal safety and tickets

- A stronger reconnect test initially found that killing the Docker CLI did not terminate the previous in-container shell. The PTY adapter now gives each terminal a runner-generated process marker and cleans up its processes before allowing a normal reconnect. A subsequent disposable-VM test verified the previous shell was gone, a new PTY worked, and a fresh generation restored the starter. This test covers the normal reconnect flow; adversarial process manipulation and browser disconnect races remain unverified.
- The runner labels test containers with expiry and performs an in-process expiry scan at startup and every ten seconds. A real VM test passed a **simulated future time** for the test session only and confirmed the container was removed. This is not a real 30-minute expiry test, nor an independent watchdog: a stopped runner can miss deadlines. Provisioning via the private service remains disabled and readiness remains 503.
- Added short-lived, hashed, single-use terminal ticket storage scoped to the lab owner and generation. Integration tests cover wrong owner, expiry, stale generation, replay and concurrent consumption. Ticket issuance is not exposed to the browser yet.
- Added database-enforced ownership for lab idempotency records. Full Go race tests and vet, disposable-Postgres migration up/down/reapply, and frontend lint/build passed. A local browser check opened a saved lesson and navigated to the next one.
- The last test VM was destroyed after the test; iximiuz free tier could not stop it while retaining state. No managed test containers remained before teardown.

### Day 2 continuation — workspace file boundary

- Added a runner-side adapter for the single allowlisted `solution.py` file, with 64 KiB limits, SHA-256 content revisions, fixed in-container helper commands, no-follow opens, regular-file and link-count checks, and atomic replacement. Helpers use Python isolated mode so a learner-controlled `sitecustomize.py` cannot inject code into trusted operations.
- A further disposable iximiuz VM test passed read/write, stale-revision rejection, traversal, symlink and hard-link rejection, a concurrent symlink/read race with successful safe reads, helper import isolation, normal PTY reconnect, reset, scoped simulated-expiry cleanup and destroy. The VM had no remaining managed containers and was destroyed after testing.
- The editor adapter is **not wired to the browser**. A terminal process can change the file between the final revision check and rename, so strict conflict handling is not proven for non-cooperating concurrent writes. Do not expose writes until this race is resolved and tested. The PTY cleanup test covers normal reconnect; adversarial process manipulation remains unverified.

### Day 2 continuation — isolated workspace ownership

- The sandbox workspace owner is now a separate non-root UID from the terminal user. The terminal can read and execute the exercise and write to `/tmp`, but cannot edit or replace `solution.py`; changes must go through the editor adapter. A private host-side file lock serializes revision checks and writes across runner instances.
- On a disposable iximiuz rootless VM, the security canary, terminal write/delete/chmod/setuid denial, two-instance conflicting saves, traversal and link checks, and an environment-clearing shell reconnect passed. Direct PTY I/O, resize, reset, simulated scoped expiry and teardown also passed. This was a direct runner test, not a browser lifecycle test.
- Browser labs remain unavailable. An independent expiry watchdog, durable worker/reconciliation, terminal ownership across runner instances, authenticated WebSocket transport, UI wiring and full browser lifecycle/security tests are still required. Terminal cleanup fails closed on errors, but cleanup under hostile concurrent process creation and runner crashes is not yet proven.

### Day 2 continuation — independent expiry process

- Added a separate `labreaper` command and systemd user timer. Reaping reports malformed labels or individual cleanup errors while continuing to inspect other managed resources.
- On an authorized disposable iximiuz VM, a real elapsed-deadline test passed with the main runner stopped: the scheduled reaper removed the expired labelled container, left a non-expired container intact, and continued past a malformed label. The test cleaned up its own containers. Go race tests and vet passed.
- This is a prototype watchdog, not a readiness gate: its availability is not checked before provisioning, its timer can run late, and container labels are not yet tied to the database expiry. Idle expiry, durable job reconciliation and browser integration remain unfinished. Admission stays disabled.

### Day 2 continuation — sandbox deadline

- The sandbox adapter now requires an explicit deadline, rejects expired or overlong deadlines, and puts that deadline in both its expiry label and its non-root main process. It checks that the deadline has not elapsed during provisioning. The database worker still needs to supply the session's actual deadline.
- An authorized iximiuz test verified that a real sandbox received the requested deadline and its main process exited after it, without a running reaper. The direct runner security, file, PTY, reset and scoped cleanup checks also passed. This does not establish hard real-time behavior under host suspension, scheduling delays or clock changes.
- Admission remains disabled: watchdog health enforcement, idle expiry, durable job reconciliation, cross-instance terminal ownership, authenticated browser transport and the browser lifecycle remain to be implemented and tested.

### Day 2 continuation — durable cleanup work

- Added a cleanup-only database worker that moves expired sessions to STOPPING, leases STOP jobs, calls the private runner over a Unix socket, and marks them EXPIRED only after confirmed destruction. Failed or interrupted cleanup remains retryable after lease expiry; provisioning and reset are still disabled.
- Job completion now locks and updates the lease and session in one transaction, checks the lease token, action, generation and deadline, and rejects stale or replayed completions. PostgreSQL integration tests cover failed cleanup, lease recovery, idempotency and expired provisioning; the worker client checks bounded runner responses.
- This is not a complete lifecycle worker. Safe provision/reset fencing, idle expiry, watchdog readiness, authenticated terminal transport, editor integration and the full browser lifecycle remain unfinished. Browser admission stays disabled.

### Day 2 continuation — reset fencing

- Added an owner-scoped database reset transition that makes the current lab unavailable before queuing cleanup. The worker destroys the current generation first, then atomically advances the generation and queues provisioning. Failed destruction is retried without advancing; expired or replaced leases cannot complete a reset. Expiry takes precedence over reset.
- Database integration tests exercise cross-owner rejection, ticket invalidation, stale and replayed leases, failed destruction and retry, generation advancement, and expiry during reset. These tests use a fake cleanup runtime, not an iximiuz browser lifecycle.
- The reset endpoint is not exposed, and the worker still cannot provision the replacement. Provisioning fencing, watchdog readiness, authenticated terminal transport, editor integration and the browser lifecycle remain incomplete. Browser admission stays disabled.

### Day 2 continuation — host-side generation fence

- Serialized sandbox creation and destruction across runner instances using a host lock. Destruction places a generation fence before inspecting or removing the container; later starts of that generation are rejected. If creation returns an error after the engine has created a container, the runner attempts cleanup and fences that generation.
- A Go race test covered concurrent creation and destruction across two runner instances. A disposable iximiuz test verified that a second runner instance could not start a destroyed generation; the direct file, terminal, reset and deadline checks also passed.
- The fence is stored in the private runtime directory and does not survive host reboot. An engine operation that completes after the client reports cancellation may also outlive the immediate cleanup attempt. Durable fencing and orphan reconciliation must address these cases before enabling provisioning. The browser editor, authenticated terminal and full browser lifecycle remain unfinished.

### Day 2 continuation — durable fences and late containers

- Fence records and lifecycle locking now use a private, runner-owned home directory. Fence creation synchronizes the file and directory. Startup fails closed if fences from the earlier runtime-directory version remain; old and new runner versions must not run together.
- The reaper now removes a fenced managed container even when its expiry has not arrived. On a disposable iximiuz VM, the direct sandbox tests passed, a simulated late container was removed, fence records survived an actual reboot, and a post-reboot simulated late container was removed using a persisted fence. No real timed-out engine request was induced.
- This provides eventual reconciliation, not instantaneous prevention: a late container can exist until the next successful sweep. Watchdog health enforcement, provisioning worker integration, authenticated browser terminal and editor integration, and the full browser lifecycle are still required. Admission remains disabled.

### Day 2 continuation — watchdog admission gate

- The independent reaper now invalidates its heartbeat before each sweep and publishes a fresh heartbeat only after successful reconciliation. Sandbox provisioning checks for a private, correctly owned heartbeat no more than 45 seconds old both before the canary and immediately before container creation. The runtime-directory heartbeat does not survive reboot.
- On a disposable iximiuz VM, stopping the systemd timer and artificially aging its heartbeat caused admission to fail; restarting the service allowed the direct sandbox lifecycle tests to pass. Backend race tests and Go vet passed. The stale-heartbeat check simulated elapsed time rather than waiting for the timeout.
- A stopped timer can still leave a fresh heartbeat for up to 45 seconds, and active labs are not yet terminated when watchdog health fails. Provisioning worker integration, authenticated browser terminal, editor integration and the full browser lifecycle remain incomplete; browser admission stays disabled.

### Day 2 continuation — provisioning worker recovery

- Added a provisioning worker path gated by the private runner readiness endpoint. The worker passes the database deadline to the runner; after an interrupted attempt, it destroys and fences the old generation before atomically queuing a replacement generation. PostgreSQL tests cover failed attempts, lease recovery, deadline propagation and successful replacement using a fake runner.
- The private runner still returns 503 for readiness and provisioning, so this path is not enabled or tested against a real container. Worker readiness, post-timeout reconciliation, authenticated terminal transport, editor integration and the browser lifecycle remain unfinished. No browser lab is advertised as available.

### Day 2 continuation — active watchdog failure

- The runner now checks watchdog health periodically and attempts to fence and remove identity-validated managed labs after two consecutive failed checks. This protects against continued execution with a failed watchdog but can discard unsaved lab work. A fresh heartbeat may still take up to 45 seconds to become stale, plus the monitor interval.
- On an authorized disposable iximiuz VM, removing the heartbeat caused the live runner to remove a labelled, non-expired test container after repeated failed checks. Provisioning remains unavailable through the private service; the real browser terminal, editor and end-to-end lifecycle remain unimplemented.
- The database does not yet reconcile a lab forcibly removed due to watchdog failure, so it could retain a stale READY state. This is an additional admission blocker until reconciliation is wired and tested.

### Day 2 continuation — missing-runtime reconciliation

- The private runner exposes a validated status check, and the worker periodically moves a confirmed missing or fenced READY generation to STOPPING and queues cleanup before marking it FAILED. Engine/status errors do not change the database, and the transition is conditional on the generation still matching. PostgreSQL tests cover missing, live, unavailable and stale-generation status; terminal tickets are denied after readiness is revoked.
- Reconciliation is periodic, leaving a window in which a removed lab can still be marked READY. Connection-time checks, authenticated transport, real provisioning and browser lifecycle testing remain incomplete; browser admission stays disabled.

### Day 2 continuation — terminal ownership recovery

- The runner now requires the operating-system account's configured home and takes a per-user singleton lock, failing startup if another runner holds it. After obtaining the lock, it stops orphaned terminal-user processes in identity-validated managed containers before serving requests. Cleanup failures fail startup closed.
- On authorized iximiuz VMs, the scoped direct test removed an orphaned terminal-user process. A separate real runner startup test removed an orphan process and rejected a second runner and an alternate home directory. The existing PTY, file, reset and deadline checks also passed. These were runner tests, not browser terminal tests.
- Authenticated WebSocket transport, editor integration, enabled provisioning and the full browser lifecycle remain unfinished. Browser admission remains disabled.
- The in-process expiry scan does not replace the missing independent host watchdog and durable reconciler. The private runner's readiness and provision routes continue to return 503. One-use ticket persistence is implemented and tested, but no authenticated WebSocket bridge is enabled.

### Day 2 continuation — editor and terminal bridge

- Added a browser editor and terminal, owner-scoped file operations with revision conflict handling, and a one-use ticket and authenticated WebSocket bridge. The private runner transports are implemented but deliberately not mounted; runner readiness and provisioning still return 503. Only the binary-search exercise is offered because it is the only implemented starter template.
- On a disposable iximiuz Ubuntu VM with a dedicated rootless Docker account and independent watchdog, the real runner passed isolation, file revision and traversal checks, private Unix-socket file and terminal transport, PTY I/O and reconnect, reset, deadline and cleanup checks. Separately, database-backed API tests passed on the VM using a test gateway; they do not prove a browser-to-real-runner lifecycle.
- Backend race tests and the web lint and production build passed locally. A real browser lifecycle, the required 10-minute idle timeout, and remaining dedicated-host security gates are still required before enabling lab admission.

### Day 2 continuation — idle timeout and combined service test

- Added a 10-minute database idle deadline. Authenticated terminal input and editor changes refresh activity; terminal pings and status polling do not. Expired labs cannot be revived and move through cleanup before EXPIRED. The independent watchdog requires database access, fences cleanup-reserved containers, and attempts to fence all managed containers when reconciliation fails.
- On a disposable iximiuz VM, a real rootless idle container was fenced and removed, and a simulated database outage closed the watchdog gate and removed another managed container. These tests aged database activity timestamps rather than waiting 10 minutes.
- The private lab service implementation passed real provisioning, editor file access, terminal, reset and stop tests. A separate authenticated end-to-end HTTP/WebSocket client passed the same flow through the web proxy, API, worker and real runner on that VM. A test-only runner build was used; the normal runner remains fail-closed.
- On retry, a real browser started a lab through the authenticated localhost tunnel, loaded `solution.py`, and connected the terminal. The test used a seeded learning path after browser path creation stalled. The disposable VM expired before browser save, execution, reconnect, reset, and stop could be verified. Learner admission remains disabled pending browser verification and the remaining security gates.

### Day 2 continuation — fresh iximiuz host

- Brought up a disposable Ubuntu 24.04 VM with rootless Docker, the pinned Python image, PostgreSQL, the independent reaper, the worker, and a private test runner. The runner's Unix-socket readiness endpoint returned 200. Direct checks passed for workspace isolation and revisions, PTY input and reconnect, generation fencing, reset, expiry, and destruction. The test command exited unsuccessfully because its separate private provisioning check returned 503.
- Automatic approval review reached its usage limit before opening the authenticated browser tunnel. Browser save, execution, reconnect, reset, and stop remain unverified. The public preview still has lab execution disabled.

### Day 2 browser verification and Day 3 Python assessment

- Restored private tunnel access. Playwright against the actual iximiuz API, worker and rootless test runner passed signup, path creation, Python provisioning, Monaco save, saved-file execution in the terminal after reconnect, starter restoration on reset and stop. The verified session reached STOPPED in generation 2. The test used local browser assets and an authenticated loopback tunnel to the remote API.
- Added six deterministic Python checks. The private runner checks the requested saved revision, executes the fixed exercise in the bounded sandbox and compares returned values outside it. Attempts and objective evidence are written in one transaction. A repeated check of the same saved revision returns the recorded attempt, and infrastructure errors produce no negative evidence. The path uses the latest assessment to display its current stage and recommendation.
- The browser recorded a real failed and passed attempt and twelve objective evidence rows. The disposable PostgreSQL integration test passed migration up/down/reapply, cross-user rejection, duplicate-revision handling and infrastructure-error behavior. Hosted execution, the Go lab template and validator, and mastery across multiple challenges remain open.
- Fixed local signup and terminal origin checks to accept both localhost and `127.0.0.1` on port 3000 in development. Verified signup through the repaired loopback proxy and confirmed the patched API rejects an unrelated origin.
- The private preview now labels the available Python lab, saves edits before checking, restores active-lab drafts in the same tab, and reloads the assessment for the saved revision. Playwright verified draft and result restoration across refresh on iximiuz. PostgreSQL integration verified that another user cannot load the saved assessment.

### Sarvam mentor work in progress

- Added a lesson sidebar and an authenticated hint endpoint that checks path ownership and reserves a per-user and shared daily request quota before calling Sarvam. The endpoint sends the question and lesson text and is disabled without `SARVAM_API_KEY`. Go tests, frontend lint and TypeScript checks passed.
- The quota migration, actual provider call, and browser flow have not been tested end to end. The Go lab remains unfinished. These changes are not deployed; the public site has no lab runner attached.
- On iximiuz, the disposable PostgreSQL integration test now passes mentor quota migration up/down, lesson ownership, CSRF rejection, hint dispatch with a test provider, and per-user quota enforcement. This test does not make a Sarvam call.
- Added and passed an iximiuz integration check that the shared daily mentor quota rejects further requests without consuming the learner's quota. The live provider and browser flow remain unverified.
