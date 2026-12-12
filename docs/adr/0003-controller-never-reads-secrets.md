# ADR 0003: The controller never reads Secrets

- Status: Accepted
- Date: 2026-12-11

## Context

The controller handles logins for several CLIs and possibly several people. If it can read Secrets, a bug or a compromise of the controller exposes every login at once. Operators often grant controllers cluster-wide Secret access for convenience.

## Decision

The controller has no `get`, `list` or `watch` permission on Secrets. Job pods receive a login only through `env` with `secretKeyRef`, which the kubelet resolves. No Secret volumes, no copying Secrets between namespaces, no reading them to check validity.

Tasks that need a credential, such as refreshing a Codex `auth.json`, run as separate workloads (a CronJob) with their own narrowly scoped ServiceAccount.

## Consequences

- A compromised controller can start jobs but cannot read credentials directly.
- The controller cannot validate a login ahead of time. `CLILogin` readiness comes from job outcomes and object metadata, not from Secret contents.
- `secretKeyRef` is namespace-local, so where login Secrets and job pods live must be decided (see the open question on Secret placement in the [design](../design.md#open-questions)). The answer cannot be "the controller copies them".
- Secrets are created by the user or an external secret manager, never by switchyard. See [integrations](../integrations.md#secret-managers).
