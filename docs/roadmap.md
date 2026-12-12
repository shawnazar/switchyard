# Roadmap

No dates. Each milestone ends with a tagged release and updated docs.

## 0. Design (now)

- Design, API sketch, ADRs, governance. This site.
- Settle the [open questions](design.md#open-questions): API group, Secret placement, usage shape.

## 1. v0.1.0: pinned runs

- kubebuilder scaffold, CI (lint, unit, envtest), SHA-pinned actions, signed images.
- `CLIRun` in pinned mode (explicit CLI, image, login). One attempt, no fallback.
- `CLILogin` with Lease slots and `maxConcurrent`.
- Job hardening: restricted PSS, sandbox runtime required by default with explicit opt-out, digest-pinned images, env `secretKeyRef` only.
- Entrypoint for Claude Code: stream capture, result file, exit 75 on usage limit.
- S3 output sink.
- Helm chart, Chainsaw e2e on kind.

## 2. v0.2.0: routing and fallback

- `CLIRoute` with ordered candidates and `allowedNamespaces`.
- Cooldowns from reset times; requeue at earliest reset.
- Entrypoints for Codex CLI (with `auth.json` refresh CronJob) and Copilot CLI.
- ValidatingAdmissionPolicies: immutability, SHA and digest pinning, single owner per route.
- `held` runs and documented external-scheduler integration.

## 3. v0.3.0: operations

- OpenTelemetry tracing and metrics, ServiceMonitor, Grafana dashboard.
- Per-CLI default-deny NetworkPolicy with egress allowlists.
- Optional MLflow exporter. See [integrations](integrations.md).

## Pending terms review

- **Gemini CLI.** Google's terms restrict third-party use of its OAuth. Not scheduled until reviewed. See [terms](terms.md#gemini-cli).

## Later

- Usage summaries normalized across CLIs.
- More CLIs, each subject to the same terms review.
