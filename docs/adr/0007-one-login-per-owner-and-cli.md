# ADR 0007: At most one login per owner and CLI, enforced at admission

> Kind names in this record predate [ADR 0010](0010-kind-names.md): CLIRun is now AgentTask, CLILogin is AgentAccount, CLIRoute is AgentRoute.

- Status: Accepted
- Date: 2026-12-11

## Context

Fallback moves a run from one CLI to another when a login hits its usage limit. If a person could hold several logins for the same CLI, the same mechanism would rotate through several accounts of one provider to get around that provider's limits. Provider terms forbid circumventing rate limits, and the project's stance is that logins are personal: one user, one account per provider, no pooling or rotation.

Documentation alone is not enough. The rule must hold even when someone creates a second `CLILogin` by mistake.

A ValidatingAdmissionPolicy cannot check uniqueness across objects: CEL sees only the object being admitted (and one optional param object), not other `CLILogin`s.

## Decision

Make uniqueness follow from object names, which the API server already keeps unique within a namespace:

- A `CLILogin`'s name must equal `<spec.owner>-<spec.cli>`. CEL validation on the CRD rejects any other name.
- `spec.owner` and `spec.cli` are immutable (CEL transition rule).
- The labels routes select on (`switchyard.shawnazar.me/owner`, `switchyard.shawnazar.me/cli`) must equal the spec fields when present, enforced by a ValidatingAdmissionPolicy (CEL; CRD validation cannot read labels), so a selector cannot match a login under a false owner or CLI.
- `spec.owner` is a DNS label and `spec.cli` is an enum, so the name is always valid and unambiguous.

Because all `CLILogin`s live in the operator namespace ([ADR 0006](0006-jobs-run-in-the-run-namespace.md)), a second login for the same owner and CLI fails with `AlreadyExists`.

Different CLIs for the same owner are allowed: falling back from one provider to another is the purpose of routing.

## Consequences

- One person has at most one login per CLI cluster-wide, with no extra controller or webhook.
- `CLILogin` names are fixed by convention, for example `alice-claude-code`. Examples and docs change to match.
- A route candidate's `loginSelector` matches at most one login per owner, which also simplifies slot selection.
- Changing a login's owner or CLI means deleting and recreating it, which also clears its cooldown history.
