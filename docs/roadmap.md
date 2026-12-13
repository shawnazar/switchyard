# Roadmap

No dates. Each milestone ends with a tagged release and updated docs, cut by the [release criteria](releasing.md). v0.1 is deliberately narrow: one CLI, pinned runs, no routing. Later milestones add what real users need, and the code stays generic throughout.

## 0. Design (now)

- Design, API sketch, ADRs, governance. This site.
- Settle the remaining [open questions](design.md#open-questions): usage shape.
- Repository hardening before any code: GitHub-hosted runners only, secret scanning with push protection, gitleaks, read-only workflow permissions, rulesets, CODEOWNERS on sensitive paths.

## 1. v0.1.0: pinned Claude Code runs

- kubebuilder scaffold, CI (lint, unit, envtest), SHA-pinned actions.
- **Claude Code only.**
- `AgentTask` in pinned mode: explicit CLI, image (by digest) and login. One attempt. No routing, no fallback.
- `held` runs released by an external scheduler; `AgentAccount` status (`activeRuns`, `cooldownUntil`, `lastQuotaEvent`) published for it.
- `AgentAccount` with Lease slots and `maxConcurrent`, `allowedNamespaces`, `allowedImages`, one login per owner and CLI ([ADR 0007](adr/0007-one-login-per-owner-and-cli.md)).
- Job in the run's namespace ([ADR 0006](adr/0006-jobs-run-in-the-run-namespace.md)), login from a Secret placed by a secret manager, env `secretKeyRef` only.
- Job hardening: restricted PSS, sandbox runtime required by default with explicit opt-out, read-only root, no ServiceAccount token, no Secret volumes, digest-pinned images.
- Workspace from a Git URL at a full commit SHA.
- Per-run settings: model, effort, max turns, timeout, usage cap, allowed tools.
- Entrypoint for Claude Code: result file and raw `stream-json` to S3-compatible storage, usage in status.
- Quota detection: exit code 75 with the reset time, reported in status and on the `AgentAccount`. Detection only.
- Minimal release pipeline: signed multi-arch image, SBOM, Helm chart as a signed OCI artifact.
- Fake CLI image and Chainsaw e2e on kind.

## 2. v0.2.0: routing and fallback

- `AgentRoute` with ordered candidates and `allowedNamespaces`.
- Fallback across CLIs on quota exhaustion; cooldowns from reset times; requeue at earliest reset.
- Entrypoints for Codex CLI (with `auth.json` refresh CronJob) and Copilot CLI, each after its terms review.
- ValidatingAdmissionPolicies beyond CRD validation: single owner per route.

## 3. v0.3.0: operations and adoption

- OpenTelemetry tracing and metrics, ServiceMonitor, Grafana dashboard.
- Per-CLI default-deny egress with allowlists.
- Optional MLflow exporter. See [integrations](integrations.md).
- Artifact Hub listing, kind quickstart recording, comparison page.

## Pending terms review

- **Gemini CLI.** Google's terms restrict third-party use of its OAuth. Not scheduled until reviewed. See [terms](terms.md#gemini-cli).

## Later

- Usage summaries normalized across CLIs.
- More CLIs, each subject to the same terms review.
