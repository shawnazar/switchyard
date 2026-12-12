# ADR 0010: Kinds are AgentTask, AgentAccount and AgentRoute

- Status: Accepted
- Date: 2026-12-12

## Context

The draft API named its kinds `CLIRun`, `CLILogin` and `CLIRoute`. The names lean on the word "CLI", read as placeholders, and say little to someone new. Nothing is released yet, so renaming costs only edits now; after v0.1 it would need a new API version and migration.

## Decision

| Before | After | Scope |
|---|---|---|
| `CLIRun` | `AgentTask` | namespaced |
| `CLILogin` | `AgentAccount` | operator namespace |
| `CLIRoute` | `AgentRoute` | cluster-scoped |

- An `AgentAccount` holds one person's login for one CLI. "Login" stays the word for the credential itself, so `LoginSecretMissing` keeps its name.
- `spec.loginRef` becomes `spec.accountRef`. The reason `LoginNotAllowed` becomes `AccountNotAllowed`.
- `spec.cli` keeps its name: it still selects which CLI runs.
- The `Agent` prefix keeps the kubectl resource names (`agenttasks`, `agentaccounts`, `agentroutes`) clear of common kinds such as Tekton's `Task` and OpenShift's `Route`.

## Consequences

- Earlier ADRs keep their original wording as a record; read their kind names through this table. All other docs use the new names.
- External callers (for example a scheduler that releases held tasks) use the new names from the first release.
