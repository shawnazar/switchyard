# API reference (sketch)

Status: draft for v1alpha1. Field names may change before the first release. The Go types in [`api/v1alpha1`](https://github.com/shawnazar/switchyard/tree/main/api/v1alpha1) are authoritative; v0.1 implements pinned runs and `AgentAccount` only. See [API stability](api-stability.md) for how the API may change.

!!! warning "Not implemented yet"
    The API group is `switchyard.shawnazar.me` ([ADR 0009](adr/0009-api-group.md)). Nothing here is implemented yet, so these manifests do not apply to a cluster.

## AgentTask

Namespaced. One coding task. The spec is immutable after creation except `held`, enforced by CEL.

### Routed run

```yaml
apiVersion: switchyard.shawnazar.me/v1alpha1
kind: AgentTask
metadata:
  name: fix-flaky-test
  namespace: team-a
spec:
  route: default-coding        # an AgentRoute
  prompt: |
    Fix the flaky test in pkg/cache and explain the cause.
  # or: promptFrom: {configMapKeyRef: {name: prompts, key: fix-flaky}}
  #     (a secretKeyRef also works; every Secret a task names must be allowed by its Namespace, see ADR 0012)
  workspace:
    gitURL: https://github.com/example/app.git
    commit: 3f2a9c1e5b7d4a6f8e0c2b4d6a8f0e2c4b6d8a0f   # full 40-char SHA
  settings:
    model: ""                  # empty means the CLI's default
    effort: medium
    maxTurns: 40
    timeoutSeconds: 3600
    maxBudgetUSD: ""           # usage cap, passed to the CLI when supported
    permissionMode: BypassPermissions  # or AcceptEdits, DontAsk; see CLI images
    retries: 0                 # ordinary failures only; quota and setup failures never retry
    allowedTools: [Read, Edit, Bash]
    disallowedTools: []
  output:
    s3:
      endpoint: https://s3.example.internal
      bucket: switchyard-runs
      prefix: team-a/
      credentials:
        accessKeyID: {name: s3-creds, key: access-key-id}
        secretAccessKey: {name: s3-creds, key: secret-access-key}
  held: false
  sandbox:
    runtimeClassName: gvisor   # optional override of the route or chart default
  fallback:
    maxAttempts: 3             # across candidates
    retryOnFailure: false      # retry non-quota failures on the same candidate
```

### Pinned run (no routing)

```yaml
spec:
  cli: claude-code
  image: ghcr.io/example/claude-code@sha256:0000000000000000000000000000000000000000000000000000000000000000
  accountRef: alice-claude-code  # an AgentAccount, named <owner>-<cli>
  prompt: Summarize open TODOs.
  workspace: {gitURL: https://github.com/example/app.git, commit: 3f2a9c1e5b7d4a6f8e0c2b4d6a8f0e2c4b6d8a0f}
```

`route` and `{cli, image, accountRef}` are mutually exclusive.

### Status

```yaml
status:
  observedGeneration: 1
  phase: Running               # Pending | Held | Running | Succeeded | Failed
  leaseName: alice-claude-code-0
  jobName: fix-flaky-test-1
  attempts:                    # one per try, oldest first; at most retries + 1
    - number: 0
      account: alice-claude-code
      jobName: fix-flaky-test-0
      result: Failed
      message: "cli exited 1 (Error)"
      startTime: "2026-12-11T12:00:00Z"
      completionTime: "2026-12-11T12:04:00Z"
    - number: 1
      account: alice-claude-code
      jobName: fix-flaky-test-1
      startTime: "2026-12-11T12:04:01Z"   # no result yet: this attempt is running
  result: ""                   # Succeeded | QuotaExhausted | Failed | Timeout | LoginSecretMissing | CommitMismatch | PatchTooLarge
  artifacts:                   # <prefix>/<namespace>/<run>-<uid>/<attempt>/
    result: s3://switchyard-runs/team-a/team-a/fix-flaky-test-6f1c2b9a/2/result.json
    stream: s3://switchyard-runs/team-a/team-a/fix-flaky-test-6f1c2b9a/2/stream.jsonl
    patch: s3://switchyard-runs/team-a/team-a/fix-flaky-test-6f1c2b9a/2/patch.diff
  quota:
    exhausted: false
    meters:                    # as the CLI last reported them, read by kind
      - {kind: five_hour, utilization: 0.42, resetsAt: "2026-12-11T17:00:00Z"}
  usage:
    inputTokens: 0
    outputTokens: 0
    turns: 0
    costUSD: "0"               # an estimate as reported by the CLI; on a subscription it is not money spent
  conditions:
    - {type: Admitted, status: "True", reason: Admitted}
    - {type: Scheduled, status: "True", reason: Scheduled}
    - {type: Running, status: "True", reason: PodRunning}
    - {type: Succeeded, status: Unknown, reason: InProgress}
```

`Admitted=False` reasons: `AccountNotFound`, `AccountNotAllowed` (wrong CLI, namespace not selected, or image not on `allowedImages`), `SandboxRequired`, `RuntimeClassNotAllowed`, `ImageNotPinned`, `UnsupportedCLI`; with routes (v0.2) also `RouteNotFound` and `RouteNotAllowed`. A task that is not admitted stays Pending and is checked again when its account, the namespace's labels or a slot change. `Scheduled=False` reasons: `Held`, `NoLoginAvailable`, `CoolingDown`, `Retrying`. `Succeeded=False` carries the result as its reason, or `AttemptsExhausted` after retries. A run started without a sandbox (chart opt-out `sandbox.required: false`) also carries a warning condition `Unsandboxed`.

`held` matters only before an attempt starts: setting it on a running task does not stop the attempt. Each attempt emits an `AttemptStarted` Event and one named after its result, such as `AttemptQuotaExhausted`, sent once and only after the result is in the task's status.

## AgentRoute

Cluster-scoped. Ordered candidates. All logins matched by a route must have the same `owner`.

```yaml
apiVersion: switchyard.shawnazar.me/v1alpha1
kind: AgentRoute
metadata:
  name: default-coding
spec:
  allowedNamespaces:
    matchLabels:
      switchyard.shawnazar.me/tenant: alice
  candidates:                  # tried in this order
    - cli: claude-code
      image: ghcr.io/example/claude-code@sha256:0000000000000000000000000000000000000000000000000000000000000000
      loginSelector: {matchLabels: {switchyard.shawnazar.me/owner: alice, switchyard.shawnazar.me/cli: claude-code}}
    - cli: codex
      image: ghcr.io/example/codex@sha256:0000000000000000000000000000000000000000000000000000000000000000
      loginSelector: {matchLabels: {switchyard.shawnazar.me/owner: alice, switchyard.shawnazar.me/cli: codex}}
    - cli: copilot
      image: ghcr.io/example/copilot@sha256:0000000000000000000000000000000000000000000000000000000000000000
      loginSelector: {matchLabels: {switchyard.shawnazar.me/owner: alice, switchyard.shawnazar.me/cli: copilot}}
```

## AgentAccount

Lives in the operator namespace. Tenants cannot create or edit it. One login belongs to one person, and a person has at most one login per CLI: the name must be `<owner>-<cli>`, `owner` and `cli` cannot change, and the owner and CLI labels, when set, must match the spec. Admission refuses an AgentAccount outside the operator namespace ([ADR 0007](adr/0007-one-login-per-owner-and-cli.md)).

```yaml
apiVersion: switchyard.shawnazar.me/v1alpha1
kind: AgentAccount
metadata:
  name: alice-claude-code     # must be <owner>-<cli>
  namespace: switchyard-system
  labels: {switchyard.shawnazar.me/owner: alice, switchyard.shawnazar.me/cli: claude-code}  # must match spec
spec:
  cli: claude-code
  owner: alice                 # a single person; never a shared account
  secretRef:                   # resolved in the namespace of the run that uses the login
    name: alice-claude-code
    key: token
  allowedNamespaces:           # namespaces whose runs may use this login
    matchLabels:
      switchyard.shawnazar.me/owner: alice
  allowedImages:               # optional: prefixes ending in "/" or full image references the token may be injected into
    - ghcr.io/example/
  maxConcurrent: 1
status:
  activeRuns: 1
  cooldownUntil: null          # set from the reset time on a quota hit
  lastQuotaEvent:
    time: "2026-12-11T12:03:00Z"
    run: team-a/fix-flaky-test
    resetsAt: "2026-12-11T17:00:00Z"
  meters:                      # last reported by any task on this account, by kind
    - {kind: five_hour, utilization: "1", resetsAt: "2026-12-11T17:00:00Z"}
  conditions:
    - {type: Ready, status: "True", reason: LastAttemptOK}
    - {type: CoolingDown, status: "False", reason: NoCooldown}
```

The login Secret lives in each namespace that uses the login, placed there by a secret manager ([ADR 0006](adr/0006-jobs-run-in-the-run-namespace.md)). The controller never reads it, not even its metadata ([ADR 0003](adr/0003-controller-never-reads-secrets.md)). A usage limit sets `cooldownUntil` to the reported reset time, or `--default-cooldown` (1 hour) when the CLI gives none. It is capped at 8 days, so a bad report cannot lock an account for longer. `CoolingDown` is True until then. `Ready` reflects recent attempt outcomes: when the kubelet cannot resolve the `secretKeyRef`, the pod reports `CreateContainerConfigError`, the attempt fails with `LoginSecretMissing`, and `Ready` turns False with that reason.
