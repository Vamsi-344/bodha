# Testing the experimental runner

The runner is not enabled for learners. Its Unix-socket service returns 503 for readiness and provisioning. The remaining blockers include an independent expiry watchdog, durable job reconciliation, terminal ownership across runner instances, authenticated WebSocket transport and browser security tests. Do not connect it to a public service or use a machine with sensitive data.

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

The command creates and destroys labelled test containers. It runs a security canary, tests terminal restrictions on the workspace, concurrent revision conflicts, the workspace file and PTY, reset, and a simulated future expiry for its own session only. A simulated expiry does not prove that an independent watchdog works or that a 30-minute deadline is enforced while the runner is down. A failed cleanup must be investigated on the disposable host. The terminal uses a different unprivileged UID from the workspace owner: edit `solution.py` through the editor; the terminal can read and run it and write to `/tmp`. Browser integration remains disabled.
