# Repository Guidelines

## Project Structure & Module Organization

The product contract lives in `docs/Bodha_Project_Specification.md`; record progress and blockers in `docs/implementation-log.md`. `backend/` holds Go code and tests, and `content/` holds trusted catalog data. The planned frontend belongs in `web/` and infrastructure in `infra/`. Avoid committing generated output or dependencies.

## Build, Test, and Development Commands

Run `cd backend && go test ./...` for the current tests and `go run ./cmd/catalogcheck ../content/catalog.yaml` to validate the initial catalog. Document setup and other commands as they become available.

## Coding Style & Naming Conventions

Follow the conventions of the language and surrounding code. Use consistent indentation and descriptive names; keep files and modules focused on a single responsibility. Add and document a formatter or linter when the project adopts its first language or framework, and run it before submitting changes.

## Testing Guidelines

Go tests use the standard testing package and `*_test.go` files alongside their packages. Add tests for behavior and bug fixes. No coverage target has been established.

## Commit & Pull Request Guidelines

There is no Git history from which to infer a commit convention. Write concise, imperative commit subjects that describe the change, such as `Add user settings page`. Pull requests should explain the purpose and behavior of the change, link relevant issues, and list the checks performed. Include screenshots for visible interface changes when applicable.

## Configuration & Agent Instructions

Keep secrets out of version control; document required configuration with a sanitized example file. When working with a library, framework, SDK, API, CLI, or cloud service, use Context7 to look up current documentation: resolve the library ID first, then query the relevant topic. This lookup is unnecessary for general programming concepts, code review, refactoring, or business-logic debugging.

Keep the Go API, trusted content, and separate lab runner isolated by explicit interfaces. Never expose an engine socket or provider key to learners. Do not represent simulated labs, provider responses, or assessment results as real; execution remains disabled until the dedicated-host security gates in the specification pass.

The experimental runner uses a pinned Python image and a rootless Docker account. Its private service and browser lab admission must remain fail-closed until expiry, reconciliation, safe workspace file operations, ticketed terminal transport, and their dedicated-host security tests are complete. `cmd/sandboxcheck` runs real containers and must only be used deliberately on a disposable, authorized Linux host.
