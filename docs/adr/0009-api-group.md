# ADR 0009: API group switchyard.shawnazar.me

> Kind names in this record predate [ADR 0010](0010-kind-names.md): CLIRun is now AgentTask, CLILogin is AgentAccount, CLIRoute is AgentRoute.

- Status: Accepted
- Date: 2026-12-11

## Context

A CRD's API group should be a DNS name its project controls, so it can never clash with another project's group. `x-k8s.io` and `k8s.io` are reserved for Kubernetes projects. Until now the docs used the placeholder `switchyard.example`.

## Decision

- The API group is `switchyard.shawnazar.me`. The maintainer controls `shawnazar.me`.
- Resources are `clirun.switchyard.shawnazar.me`, `clilogin.switchyard.shawnazar.me` and `cliroute.switchyard.shawnazar.me`, starting at `v1alpha1`.
- Labels, annotations and finalizers the project owns use the same prefix, for example `switchyard.shawnazar.me/owner`.

## Consequences

- The group is tied to the maintainer's domain. If the project moves to a neutral home later, a new group means a migration (new CRDs, conversion or recreation of objects), so a move should happen before `v1beta1` if at all.
- The domain must stay registered for as long as the API is in use, even though nothing is served from it.
