# ADR 0008: Job pod shape, credential separation and run results

> Kind names in this record predate [ADR 0010](0010-kind-names.md): CLIRun is now AgentTask, CLILogin is AgentAccount, CLIRoute is AgentRoute.

- Status: Accepted
- Date: 2026-12-11

## Context

A job runs an AI agent over repository content that may be hostile. A prompt injection can make the agent run any command its tools allow. Each credential reachable from the agent's container can be read or misused by that injection, and an untrusted repository can carry settings files that change how the CLI behaves. Subscription logins also carry a billing risk: a stray API key or base-URL variable can move a run onto metered API billing or another provider without anyone noticing.

## Decision

### One credential per container

- **Clone init container.** It holds only the optional `workspace.credentials`. It fetches `workspace.commit` and checks that `HEAD` equals the requested full SHA; otherwise the run fails with result `CommitMismatch`.
- **CLI container.** It holds only the login token, as the CLI's own variable (for Claude Code, `CLAUDE_CODE_OAUTH_TOKEN` from the login's `secretKeyRef`). It has no S3 or Git credentials.
- **Upload container.** It holds only the S3 `secretKeyRef`s. It waits for the CLI container to finish, reads the shared workspace and output `emptyDir`s, and uploads the artifacts. An injected agent can choose what lands in the run's own artifact prefix, but it cannot reach the S3 keys or write anywhere else.

### Pod security

- Restricted Pod Security Standard on every container: `runAsNonRoot`, `readOnlyRootFilesystem`, drop ALL capabilities, `allowPrivilegeEscalation: false`, seccomp `RuntimeDefault`.
- `emptyDir`s for `HOME`, `/tmp`, the workspace and output. No Secret volumes. `automountServiceAccountToken: false`.
- Sandbox RuntimeClass as in [ADR 0005](0005-sandbox-required-by-default.md), chosen from a chart-level allowlist.
- Images by digest, matched against the login's `allowedImages` ([ADR 0006](0006-jobs-run-in-the-run-namespace.md)).

### Billing and settings safety (Claude Code)

- `CLAUDE_CODE_SUBPROCESS_ENV_SCRUB=1`, so subprocesses the CLI starts (shell commands, hooks, MCP servers) do not receive the token. See the [Claude Code environment variables](https://code.claude.com/docs/en/env-vars).
- Start the CLI with `--setting-sources user`, so `.claude/` settings in the untrusted repository are not loaded. Managed settings shipped in the image still apply; switchyard never mounts or overrides settings.
- No environment passthrough except an allowlist: `TRACEPARENT` and `OTEL_*`. As defense in depth, admission also refuses any run that requests a variable that changes the provider or billing: `ANTHROPIC_API_KEY`, `ANTHROPIC_AUTH_TOKEN`, `ANTHROPIC_BASE_URL`, `ANTHROPIC_PROFILE`, `AWS_BEARER_TOKEN_BEDROCK`, `ANTHROPIC_VERTEX_PROJECT_ID`, `ANTHROPIC_FOUNDRY_*` and `CLAUDE_CODE_USE_*`. Each later CLI gets an equivalent list.

### Attempts and timeouts

- One Job per attempt, `backoffLimit: 0`, `restartPolicy: Never`.
- `settings.retries` defaults to 0 and applies only to ordinary failures. `QuotaExhausted`, `LoginSecretMissing`, `CommitMismatch` and `PatchTooLarge` never retry inside switchyard; the run ends and the caller decides.
- One timeout, enforced twice: by the CLI wrapper at `timeoutSeconds`, and by the Job's `activeDeadlineSeconds` set slightly higher.
- A released run whose login is cooling down stays Pending with `Scheduled=False`, reason `CoolingDown`. switchyard never starts a run against a cooling login.

### Results

- Artifacts go under `<prefix>/<namespace>/<run>-<uid>/<attempt>/`, so a reused run name never overwrites older artifacts.
  - `stream.jsonl`: the raw output stream.
  - `result.json`: the CLI's final result.
  - `patch.diff`: `git add -A && git diff --cached --binary <commit>`, so new files are included and nothing from `.git` is. Over a configurable size cap, the run fails with result `PatchTooLarge`.
- The runner never pushes to Git or calls other services. What happens to the patch is the caller's decision.
- `status.quota.meters[]`: `{kind, utilization, resetsAt}` from the CLI's last rate-limit report, also stored as the login's last known meters on `CLILogin` status. Meters are read by `kind` as reported, never hard-coded, because plans differ in which meters they have.
- `status.usage.costUSD` is labelled an estimate. On a subscription it is not money spent.

## Consequences

- A compromised agent can read only the login token, which the scrub keeps away from its subprocesses, and the workspace. It cannot reach storage or Git credentials, and it cannot switch billing.
- A pod has three containers, which adds a little start-up time.
- Callers that schedule ahead of quota limits can read meters on `CLILogin` instead of waiting for exit code 75.
- The rate-limit event format comes from captured CLI output and is covered by fixture tests ([quota detection as versioned data](../roadmap.md)). A CLI update that changes it shows up as a failing test.
