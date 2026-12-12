# ADR 0002: Build new, borrow patterns from Kelos

- Status: Accepted
- Date: 2026-12-11

## Context

[Kelos](https://github.com/kelos-dev/kelos) (Apache-2.0) already runs AI coding agents as Kubernetes workloads. It has useful pieces: per-CLI environment mapping, an entrypoint that captures the agent's output stream, and a CronJob that refreshes Codex's `auth.json`.

switchyard's core is different: quota-aware routing across logins, cooldowns, Lease-based slots, `held` runs for external schedulers, and a controller that never reads Secrets. Retrofitting those into another project's API and controller would mean fighting its model.

## Decision

Build switchyard as a new kubebuilder project with its own API. Borrow patterns from Kelos where they fit: per-CLI env mapping, entrypoint and stream capture, and Codex `auth.json` refresh through a separate CronJob.

If any Kelos code is copied (not just the idea), the copied files keep their license header, and the `NOTICE` file credits Kelos with its copyright line. A `NOTICE` file exists from the start so this is not forgotten.

## Consequences

- We own the API and can shape it around routing and fallback.
- We do not inherit Kelos features we do not need.
- Attribution is tracked in `NOTICE` and in the PR that copies code.
