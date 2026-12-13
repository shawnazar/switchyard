# Design

Status: draft. Nothing here is implemented yet. Decisions with lasting impact are recorded as [ADRs](adr/0001-job-runner-not-proxy.md); this page is the overall picture.

## Goals

- Run official AI coding CLIs (Claude Code, OpenAI Codex CLI, GitHub Copilot CLI, and Gemini CLI once its terms are reviewed) as Kubernetes Jobs, unmodified.
- Use the user's own subscription logins or API keys.
- Route each task to a CLI and login with quota left, and fall back when a CLI reports its usage limit.
- Track cooldowns until each login's limit resets.
- Keep credentials away from the controller: only job pods ever see a login.
- Let an external scheduler keep the final say over when work starts.

## Non-goals

- **Not a model proxy.** No endpoint answers prompts. No `ANTHROPIC_BASE_URL` (or similar) interception. See [ADR 0001](adr/0001-job-runner-not-proxy.md).
- No sharing or pooling of accounts across people.
- No patched or wrapped CLIs beyond a thin entrypoint that captures output and maps the quota signal to an exit code.
- No token accounting for billing purposes. Usage figures are reported as the CLI reports them.

## Architecture

```mermaid
flowchart TB
  subgraph tenant[Tenant namespace]
    run[AgentTask]
    job["Job: run-attempt"]
    sec[(Login Secret, placed by a secret manager)]
  end
  subgraph op[Operator namespace]
    ctrl[Controller]
    login[AgentAccount]
    lease[("Lease per login slot")]
  end
  route[AgentRoute, cluster-scoped]
  run --> ctrl
  route --> ctrl
  login --> ctrl
  ctrl --> lease
  ctrl --> job
  sec -. env secretKeyRef .-> job
  job --> s3[(S3 sink)]
```

Jobs run in the AgentTask's namespace, and the login Secret is placed in that namespace by a secret manager operator. `secretKeyRef` is namespace-local, so this keeps every reference in the run resolvable and lets per-namespace policy govern the pods. See [ADR 0006](adr/0006-jobs-run-in-the-run-namespace.md).

## Resources (v1alpha1)

Full field sketch with YAML in the [API reference](api.md). Summary:

- **AgentTask** (namespaced). One task. Either a `route` or an explicit `{cli, image, accountRef}` (pinned mode, no routing). Prompt inline or from a ConfigMap or Secret key. Workspace is a Git URL plus a full commit SHA. Settings: model, effort, maxTurns, timeoutSeconds, usageCap, allowedTools. Output to an S3 sink. `held` flag. Retry and fallback policy. The spec is immutable through CEL except `held`.
- **AgentRoute** (cluster-scoped). Ordered candidates, each `{cli, image, loginSelector}`, plus an `allowedNamespaces` selector.
- **AgentAccount** (operator namespace; tenants cannot write it). One login of one person, named `<owner>-<cli>` so a person has at most one login per CLI ([ADR 0007](adr/0007-one-login-per-owner-and-cli.md)): `cli`, `owner`, `secretRef` (resolved in the run's namespace), `allowedNamespaces`, optional `allowedImages`, `maxConcurrent` (default 1). Status shows `cooldownUntil`, `activeRuns`, `lastQuotaEvent` and Ready / CoolingDown conditions.

### AgentTask lifecycle

| Condition | Meaning | Reasons when false |
|---|---|---|
| Admitted | Spec passed validation, the namespace may use the route and the login, and a sandbox runtime is set (unless opted out) | `RouteNotAllowed`, `RouteNotFound`, `AccountNotFound`, `AccountNotAllowed`, `SandboxRequired`, `RuntimeClassNotAllowed`, `ImageNotPinned`, `UnsupportedCLI` |
| Scheduled | A login slot is held and the Job exists | `Held`, `NoLoginAvailable`, `CoolingDown`, `Retrying` |
| Running | The Job's pod is running | |
| Succeeded | The CLI exited 0 and artifacts were uploaded | `QuotaExhausted`, `Failed`, `Timeout`, `AttemptsExhausted` |

`status.phase` summarizes these (Pending, Held, Running, Succeeded, Failed). `status.attempts[]` records each try: `number`, `account`, `jobName`, `result`, `message` and times; the last one is current while it has no result. `status.observedGeneration` follows the usual convention.

How an attempt's result is decided: the exit codes are authoritative, because the entrypoint sets them after the agent's processes are gone. Clone exit 3 is `CommitMismatch`. CLI exit 0 is `Succeeded`, 75 `QuotaExhausted`, 124 `Timeout`; any other exit is `Failed`, or `PatchTooLarge` when the report says so. A Job that hits its deadline with no CLI exit is `Timeout`. The CLI's termination report adds usage, meters and a message but cannot turn a failure into a success or a quota hit, since the agent ran in that container. Artifact URIs come from the uploader's report and are kept only if they are under the attempt's own prefix. A pod stuck on `CreateContainerConfigError` ends the attempt at once and deletes its Job: `LoginSecretMissing` when it is the CLI container. A recorded attempt whose Job was never created gets it created; a Job that existed and disappeared ends the attempt as `Failed`, so work never runs twice by surprise.

## Routing and fallback

1. Resolve candidates: the route's list in order, or the single pinned candidate.
2. For each candidate, list matching AgentAccounts and skip any with `cooldownUntil` in the future or no free slot.
3. Acquire a slot (below), write `status.leaseName`, then create the Job.
4. On exit code 75 the entrypoint has written the reset time. The controller sets the login's `cooldownUntil`, records the attempt, frees the slot and moves to the next candidate.
5. Any other failure follows the run's retry policy and does not trigger a cooldown.
6. If every candidate is cooling down, the run stays Pending with `Scheduled=False, reason=CoolingDown` and is requeued at the earliest reset.

Fallback never crosses owners: all logins in a route's candidates must have the same `owner`. Admission rejects routes that mix owners (see [Terms of use](terms.md)).

## Concurrency: one Lease per login slot

Each login has `maxConcurrent` slots, each backed by a `coordination.k8s.io/v1` Lease named `<login>-<i>` in the operator namespace.

- **Acquire** by `Create`. `AlreadyExists` means the slot is busy; try the next index.
- **holderIdentity** is the AgentTask UID.
- **Stale takeover**: only when the holder task no longer exists, its name now belongs to a task with a different UID, or it has finished. Never by time alone: slot Leases have no duration. Takeover is an `Update` with a `resourceVersion` precondition; a conflict means another reconcile won, so move on.
- **Reads** of Leases and holder tasks go to the API server, not the informer cache, so a stale cache cannot hand one task two slots or take a live task's slot.
- **Labels**: slot Leases carry `switchyard.shawnazar.me/slot`; the account, task namespace and task name are annotations, because account names can exceed the label value limit.
- **Ordering**: write `status.leaseName` before creating the Job, so a crash between the two leaves a record the next reconcile can resume or release.
- **Release**: delete the Lease when the attempt ends, with UID and `resourceVersion` preconditions, and only if this task holds it.
- `AgentAccount.status.activeRuns` counts held slots, updated whenever a slot Lease changes. RBAC for Leases is a Role in the operator namespace only.

## Jobs

- Deterministic name `<run>-<attempt>`, so a retried reconcile finds the existing Job instead of creating a second one.
- `restartPolicy: Never`, `backoffLimit: 0`; retries are attempts owned by the controller, not pod restarts.
- One timeout enforced twice: the entrypoint stops the CLI at `settings.timeoutSeconds`, and `activeDeadlineSeconds` is set slightly higher.
- `podFailurePolicy` with `FailJob` on exit code 75, so a quota hit fails fast and is distinguishable from other failures.
- `ttlSecondsAfterFinished` so finished Jobs do not pile up.
- Job names longer than 63 characters are shortened with a hash of the task name, so they stay deterministic and fit the `job-name` pod label.
- `settings.retries` defaults to 0 and covers ordinary failures only. `QuotaExhausted`, `LoginSecretMissing`, `CommitMismatch` and `PatchTooLarge` never retry inside switchyard ([ADR 0008](adr/0008-job-pod-shape-and-credential-separation.md)).
- A **finalizer** on AgentTask deletes its Job and frees its Lease. Owner references cannot cross namespaces, so the Lease in the operator namespace needs explicit cleanup.

### Containers

Each pod has three containers, each holding one credential ([ADR 0008](adr/0008-job-pod-shape-and-credential-separation.md)):

- a clone init container with the optional Git credentials, which fails the run as `CommitMismatch` (exit code 3) unless `HEAD` equals the requested SHA. It runs the git CLI with a locked-down configuration: https only, no redirects, no hooks, no submodules, no system or global config, and no inherited environment. It fetches the exact commit shallowly, falling back to a full fetch when the server refuses a bare SHA. The token reaches git only as an HTTP header in per-process configuration, scoped to the repository's origin, so it is never written to `.git/config`, the remote URL or any file in the workspace. It is sent as HTTP Basic auth with the username `x-access-token`, which GitHub, GitLab and Gitea accept for tokens;
- the CLI container with only the login token;
- an upload container with only the S3 credentials. It is a native sidecar (an init container with `restartPolicy: Always`): Kubernetes stops it only after the CLI container exits, and it uploads whatever is in the output directory within the termination grace period. Its exit code does not decide the pod's outcome, so a quota hit, crash or timeout still uploads the stream.

Only two volumes are shared, each by one pair of containers: the workspace (clone to CLI) and the output directory (CLI to uploader, read-only for the uploader). Each container has its own `/tmp`, so files the clone container leaves behind never reach the CLI. The clone container must not leave credentials in the workspace's `.git`. The pod spec is covered by golden-file tests in `internal/job`, so any change to it shows up in review.

The inline `prompt` is capped at 64 KiB because it reaches the CLI as an environment variable. Longer prompts use `promptFrom.configMapKeyRef`, which is mounted as a read-only file. ConfigMap volumes are allowed; Secret volumes are not.

Artifacts go under `<prefix>/<namespace>/<run>-<uid>/<attempt>/`: `stream.jsonl`, `result.json` and a size-capped `patch.diff`. The runner never pushes to Git.

The uploader treats the output directory as untrusted, because the agent controls the CLI container that wrote it. It uploads only those three file names and opens each without following symlinks, without blocking on a FIFO, and only if it is a regular file of at most 1 GiB. A symlink to its own `/proc/self/environ` would otherwise upload the bucket keys. It waits for SIGTERM, which Kubernetes sends to a native sidecar only after the CLI container has exited (also when the pod is deleted or hits its deadline), so the files are complete. It then uploads within the grace period and writes the S3 URIs, plus any per-file errors, to its termination message as JSON. A missing file is skipped. It exits 0 either way, since errors are in the report. Checksum trailers are sent only when required, because many S3-compatible stores reject them. CI runs it against SeaweedFS.

### Entrypoint

A small entrypoint wraps each CLI. It maps per-CLI environment variables, captures the raw stream (for example Claude Code's `stream-json`), writes the final result file, and maps each CLI's usage-limit message to exit code 75 with the reset time written to the termination message. It also reports the CLI's quota meters, read by kind, and its usage figures. It does not change prompts or responses. The contract between this container and the controller (exit code 75 for a usage limit, 124 for a timeout, artifact file names, and a JSON report in the termination message, at most 4096 bytes and never containing prompts, output or credentials) is shared with a fake CLI that tests use instead of a real one. For Claude Code it sets `CLAUDE_CODE_SUBPROCESS_ENV_SCRUB=1` and starts the CLI with `--setting-sources user`, so settings in the untrusted repository are not loaded.

Detection is data, not code: each CLI has versioned rules (`internal/quota/rules/<cli>.yaml`) naming which events carry the result, usage and rate-limit reports, which statuses mean a limit was hit, and which error messages mean the same when no event was seen. Unknown events and fields are ignored, so a CLI update that adds output changes nothing. Each rule set is tested against fixtures of scrubbed CLI output with their expected outcomes; a CLI update that changes its output shows up as a failing test. A lint keeps token-shaped strings, emails, home paths and session or account ids out of fixtures, and `hack/scrub-fixture` replaces them in captured output. Patterns come from Kelos ([ADR 0002](adr/0002-build-new-borrow-from-kelos.md)). How to build a CLI image with the entrypoint, and exactly what it runs: [CLI images](cli-images.md).

Codex subscription logins use an `auth.json` that needs periodic refresh. A separate CronJob refreshes it, so the controller still never reads the Secret.

## Security

See the [threat model](threat-model.md) for who is trusted with what and what an attacker can reach.

### Job pods

- Restricted Pod Security Standard: `runAsNonRoot`, `readOnlyRootFilesystem`, drop ALL capabilities, seccomp `RuntimeDefault`, no privilege escalation.
- `automountServiceAccountToken: false`.
- Sandbox runtime required by default ([ADR 0005](adr/0005-sandbox-required-by-default.md)). `sandbox.runtimeClassName` defaults to `gvisor`; Kata or any RuntimeClass works, overridable per route or run. With `sandbox.required: true` (default) a run without one gets `Admitted=False, reason=SandboxRequired`. `sandbox.required: false` is an explicit opt-out for kind and similar clusters; those runs get an `Unsandboxed` warning condition and Event.
- Credentials only through `env` with `secretKeyRef`, one credential per container. No Secret volumes.
- No environment passthrough except `TRACEPARENT`, `OTEL_*` and the operator's proxy variables (`HTTPS_PROXY`, `HTTP_PROXY`, `NO_PROXY`, set from the chart, never from a task). Admission refuses variables that change the provider or billing, such as `ANTHROPIC_API_KEY`, `ANTHROPIC_BASE_URL` or `CLAUDE_CODE_USE_*`.
- Images pinned by digest, supplied per route or per run.
- Default-deny NetworkPolicy with an egress allowlist per CLI (provider API hosts, the Git host, the S3 endpoint, DNS), or an HTTP CONNECT proxy that allows only those hosts ([Integrations](integrations.md#outbound-proxy)).

### Controller

- No `get`, `list` or `watch` on Secrets ([ADR 0003](adr/0003-controller-never-reads-secrets.md)).
- Roles over ClusterRoles where possible. No wildcards. AgentAccounts and Leases are reached through a Role in the operator namespace; Jobs and pods cluster-wide, or only in the chart's `tenantNamespaces` ([Install](install.md#tenant-namespaces)).
- Metrics on `:8443` behind controller-runtime authentication and authorization.

### Admission

CEL only, no webhooks. CRD validation covers each object on its own: spec immutability except `held`, full 40-character commit SHAs, digest-pinned images, and AgentAccount names `<owner>-<cli>`. ValidatingAdmissionPolicies in `config/policy` cover what CRD validation cannot see:

| Policy | Refuses |
|---|---|
| `account-labels` | An AgentAccount whose owner or CLI label differs from its spec ([ADR 0007](adr/0007-one-login-per-owner-and-cli.md)). |
| `account-namespace` | An AgentAccount outside the operator namespace. The binding names the namespace (`switchyard-system` in `config/default`). |
| `task-secrets` | An AgentTask that references a Secret (prompt, workspace credentials or S3 credentials) not listed in the annotation `switchyard.shawnazar.me/allowed-secrets` on its Namespace. With no annotation, no Secret may be referenced ([ADR 0012](adr/0012-task-secret-allowlist.md)). |
| `job-credentials` | A Job labelled `app.kubernetes.io/managed-by: switchyard` that uses `envFrom`, mounts a Secret (also through a projected volume), or sets a variable that changes the provider or billing (`ANTHROPIC_API_KEY`, `ANTHROPIC_AUTH_TOKEN`, `ANTHROPIC_BASE_URL`, `ANTHROPIC_PROFILE`, `AWS_BEARER_TOKEN_BEDROCK`, `ANTHROPIC_VERTEX_PROJECT_ID`, `ANTHROPIC_FOUNDRY_*`, `CLAUDE_CODE_USE_*`). |

AgentTasks have no environment field, so a task cannot ask for a variable at all; `job-credentials` catches a controller bug that would add one, not a compromised controller, which could leave the label off. RBAC keeps tenants from creating AgentAccounts. The single-owner rule for routes arrives with routes in v0.2. Checks that need a lookup (the account exists, the namespace and image are allowed) are done by the controller and reported as `Admitted=False`.

## External schedulers

A caller that already has a queue (for example a token-aware governor) can keep control:

- Create runs with `held: true`. switchyard never starts a held run. The scheduler flips `held` to false when it decides.
- Read `AgentAccount` status (`cooldownUntil`, `activeRuns`, `lastQuotaEvent`) to decide.
- Use pinned mode to choose the exact CLI, image and login.

See [ADR 0004](adr/0004-held-runs-external-scheduler.md).

## Observability and integrations

Details in [Integrations](integrations.md). In short:

- OpenTelemetry: a span per AgentTask with child spans per attempt, W3C `traceparent` from an AgentTask annotation passed to the job as `TRACEPARENT`, metrics for runs, quota events, cooldowns, lease wait and duration, configurable OTLP endpoint. Claude Code's own OTel variables pass through when configured.
- Prometheus: metrics on `:8443`, optional ServiceMonitor.
- MLflow: optional exporter logging each run with params, metrics and artifacts.
- Kubernetes Events on AgentTask for each attempt and fallback.
- Works with Argo Workflows (wait on `Succeeded`), Kyverno or Gatekeeper, and External Secrets, Infisical or Sealed Secrets as the source of login Secrets.

## Stack

| Area | Choice |
|---|---|
| Scaffolding | kubebuilder v4.16, `go/v4` layout |
| Runtime | controller-runtime v0.25, Go 1.24 or newer |
| API linting | kube-api-linter |
| Admission | ValidatingAdmissionPolicy |
| Tests | envtest (unit and integration), Chainsaw (declarative e2e), kind |
| Packaging | Helm chart |

## Open questions

1. **Gemini CLI.** Google's terms restrict third-party use of its OAuth. Support is pending a terms review; API keys may be the only acceptable path.
2. **Usage reporting.** Each CLI reports usage differently. The common shape of `status.usage` is not settled.
