# Testing the experimental runner

The public preview has lab execution disabled. The normal runner's Unix-socket service returns 503 for readiness and provisioning. The private lab service and database-aware idle watchdog were exercised on a disposable host with a test-only build. Do not connect that build to a public service or use a machine with sensitive data.

Use only an authorized, disposable Linux VM. The recorded test used Ubuntu 24.04, a dedicated non-sudo user with no access to the rootful Docker socket, rootless Docker, cgroup v2 with the `cpu`, `memory` and `pids` controllers delegated, and sufficient disk and memory. See the [Docker rootless documentation](https://docs.docker.com/engine/security/rootless/) for setup and verify those conditions on the actual host; merely installing Docker does not prove that limits are enforced.

Pre-pull the image referenced by `runner.Image` as the dedicated runner user before testing. Learner requests must never trigger image pulls. Build the test binary on a trusted machine for the VM's architecture, for example:

```sh
cd backend
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -o /tmp/bodha-sandboxcheck ./cmd/sandboxcheck
```

Copy the binary to the disposable VM. As the dedicated rootless runner user, with `HOME` set to that user's home and its rootless Docker service running, execute:

```sh
BODHA_SANDBOX_TEST=1 /path/to/bodha-sandboxcheck
```

The command creates and destroys labelled test containers. It runs a security canary, tests terminal restrictions on the workspace, concurrent revision conflicts, private Unix-socket file and terminal transports, reset, and simulated expiry for its own session only. It also tests container exit at a short real deadline. A simulated expiry does not prove a real 30-minute deadline is enforced while the runner is down. A failed cleanup must be investigated on the disposable host. The terminal uses a different unprivileged UID from the workspace owner: edit `solution.py` through the editor; the terminal can read and run it and write to `/tmp`. Browser integration remains disabled.

## Independent expiry sweeps

The experimental reaper runs separately from the runner. On a dedicated, authorized host with a configured and lingering rootless runner account, build `cd backend && go build -o bodha-labreaper ./cmd/labreaper`. Install that binary as the runner user at `~/.local/bin/bodha-labreaper`, and copy `infra/systemd/bodha-labreaper.service` and `infra/systemd/bodha-labreaper.timer` to `~/.config/systemd/user/`. Create a runner-owned `~/.config/bodha/labreaper.env` with mode `0600` containing `DATABASE_URL` for the same database used by the worker. Run `systemctl --user daemon-reload` followed by `systemctl --user enable --now bodha-labreaper.timer`. Check `systemctl --user status bodha-labreaper.timer` and the service journal; alert on failed sweeps. Never run the reaper with a privileged Docker account.

The timer starts a sweep after activation and again after each sweep finishes. It queues labs idle for 10 minutes and independently fences cleanup-reserved generations, then removes expired or fenced containers. The reaper clears its heartbeat before every sweep and publishes a new one only after database and runtime reconciliation succeed. If reconciliation fails it attempts to fence all managed labs while admission remains closed. The runner checks watchdog health every 10 seconds and attempts the same cleanup after two failed checks; unsaved lab work can be lost. A fresh heartbeat may remain valid for 45 seconds after the timer stops; scheduling, database outages, host suspension, runtime failure and clock changes can delay cleanup. Terminal input and editor changes count as activity, while pings and polling do not. The worker separately finalizes cleanup and reconciles missing READY labs. Keep browser admission disabled until end-to-end browser security tests pass.

Creation and destruction are serialized across runner instances. Destruction writes and synchronizes a fence in the private `~/.bodha-runner` state directory before removing a generation. The reaper removes fenced containers even if they appear later and have not reached their expiry. An engine request that finishes after a timeout may still create a container until the next sweep; watchdog health and admission controls must be enforced before provisioning is exposed. Fence files accumulate and must not be deleted while stale work may exist.

The runner requires the operating-system account's configured home directory and takes a singleton lock in that account's private runtime directory before serving requests. At startup it stops terminal-user processes in validated managed containers before accepting terminal work. A failed or ambiguous cleanup prevents startup. This recovery can interrupt unsaved terminal work; browser terminal access is still disabled.

When upgrading from the earlier experimental runtime-directory fences, stop every old runner, worker and reaper first. The new runner refuses to start while legacy `/run/user/<uid>/bodha-*.stopped` files exist; preserve and migrate those fences before removing the legacy files. Do not mix old and new runner versions, because their lifecycle locks live in different directories. This is an operator-only migration, not an automated upgrade procedure.

## Database cleanup worker

`cd backend && go run ./cmd/labworker` starts the experimental worker. Set `DATABASE_URL` and an absolute `BODHA_RUNNER_SOCKET` for the private runner socket; run it as an account authorized to access that socket. The worker queues expired sessions, leases STOP jobs, calls the private destroy endpoint, and marks sessions expired only after successful cleanup. For a RESET job it destroys the old generation before atomically queuing a new generation for provisioning. The worker will lease provisioning work only if the runner's readiness endpoint returns 200; the current endpoint deliberately returns 503. On a provisioning retry it destroys and fences the old generation before atomically queuing a new one. Browser access remains disabled.

## Browser lifecycle test

On a disposable host, use the test-only runner build with the private `runner.LabHandler`, the migration-backed API, the worker and the independent reaper. Apply all migrations. Configure the API with `APP_ENV=development` and `APP_ORIGIN=http://127.0.0.1:3000`. Tunnel the API to a local loopback port and set `BODHA_API_ORIGIN` to that tunneled origin when starting the web app. Keep the web app on `127.0.0.1:3000`.

After installing the browser with `npx playwright install chromium` in `web/`, put a fresh disposable invite in `BODHA_LAB_TEST_INVITE` and run `BODHA_LAB_TEST_ORIGIN=http://127.0.0.1:3000 npx playwright test`. If using locally installed Chrome, set `BODHA_LAB_TEST_BROWSER_CHANNEL=chrome`. The test consumes the invite and resets and stops the lab it starts. It asserts a real failing revision, a passing saved revision, editor-to-PTY output after reconnect, starter restoration after reset, and terminal lab state after stop.
