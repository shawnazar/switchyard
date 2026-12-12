# ADR 0004: Held runs for external schedulers

> Kind names in this record predate [ADR 0010](0010-kind-names.md): CLIRun is now AgentTask, CLILogin is AgentAccount, CLIRoute is AgentRoute.

- Status: Accepted
- Date: 2026-12-11

## Context

Some users already run a queue that decides when coding work should start, for example a governor that tracks token budgets or business hours. If switchyard always started runs as soon as a login was free, those users would have to keep runs out of the cluster until the last moment, losing visibility and validation.

## Decision

- `CLIRun.spec.held` (bool). When true, switchyard admits and validates the run but never starts it. `Scheduled` is False with reason `Held`. The external scheduler sets `held: false` to release it. `held` is the only spec field that can change after creation.
- `CLILogin.status` exposes `cooldownUntil`, `activeRuns` and `lastQuotaEvent` so the scheduler can make informed decisions.
- Pinned mode (explicit `cli`, `image`, `loginRef`) lets the scheduler choose exactly what runs, bypassing routing.

## Consequences

- The external scheduler keeps the final say on when; switchyard keeps the say on how (hardening, slots, cooldowns). A released run still waits for a free slot and respects cooldowns.
- switchyard does not need its own priority or budget logic in early versions.
- Clients need `patch` on `clirun` objects to release them. RBAC examples will show a scheduler role limited to that.
