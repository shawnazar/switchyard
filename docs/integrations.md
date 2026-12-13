# Integrations

Status: design. None of this is implemented yet.

## Sandbox runtimes

A sandboxed runtime is required by default ([ADR 0005](adr/0005-sandbox-required-by-default.md)). switchyard does not care which one, as long as it is a RuntimeClass.

| Setting | Default | Meaning |
|---|---|---|
| `sandbox.runtimeClassName` | `gvisor` | RuntimeClass for job pods. Kata or any other RuntimeClass works. A route or run can override it. |
| `sandbox.required` | `true` | A run that would start without a sandbox runtime is refused: `Admitted=False`, reason `SandboxRequired`. |

**Opting out.** Set `sandbox.required: false` for development or clusters without a sandbox runtime (kind, some managed clusters). Runs then start under the default runtime and get an `Unsandboxed` warning condition and Event. Know what this risks: the job runs an AI agent over untrusted repository content, with network access to its provider, separated from the node only by ordinary container isolation. A prompt injection in the repository plus a container escape reaches the node. Do not opt out on clusters that hold anything you care about.

### Where sandbox runtimes are available

| Platform | Runtime | RuntimeClass | Source |
|---|---|---|---|
| containerd (any distro) | gVisor `runsc` shim | your choice, e.g. `gvisor` | [gVisor containerd quick start](https://gvisor.dev/docs/user_guide/containerd/quick_start/) |
| k3s | gVisor `runsc` via k3s's containerd config template | your choice | **Unverified.** k3s docs do not cover runsc directly; follow the gVisor containerd guide and k3s's `config.toml.tmpl` mechanism. |
| GKE | GKE Sandbox (gVisor) | `gvisor` (also `microvm`) | [GKE Sandbox how-to](https://cloud.google.com/kubernetes-engine/docs/how-to/sandbox-pods) |
| AKS | Pod Sandboxing (Kata) | `kata-vm-isolation` | [AKS pod sandboxing](https://learn.microsoft.com/en-us/azure/aks/use-pod-sandboxing) |
| EKS, others | | | **Unverified.** Not checked. |

## OpenTelemetry

The OTLP endpoint is configurable (`otel.endpoint`, standard `OTEL_*` variables honored). Nothing is exported unless configured.

**Traces.** One span per AgentTask, with a child span per attempt. If the AgentTask has a W3C `traceparent` annotation, the run span joins that trace and the job pod gets `TRACEPARENT` in its environment, so a caller's trace covers the whole run. Reconciles get their own spans; outbound HTTP uses `otelhttp`.

**Metrics.**

| Metric | Labels |
|---|---|
| Runs completed | cli, route, outcome |
| Quota events | cli, login |
| Login cooldown seconds remaining | login |
| Lease wait time | login |
| Run duration | cli, route, outcome |
| Tokens and cost, when the CLI reports them | cli, model |

Login labels use the AgentAccount name, never Secret data.

**Logs.** Structured JSON from the controller, with trace and run identifiers.

**CLI telemetry pass-through.** Claude Code has its own OpenTelemetry support (`CLAUDE_CODE_ENABLE_TELEMETRY`, `OTEL_*`). When configured on a route or run, those variables are passed to the job unchanged. switchyard does not alter what the CLI exports.

## MLflow (optional exporter)

When `mlflow.trackingURI` is set, each AgentTask is logged to MLflow as a run:

- Params: cli, model, route, login alias (the AgentAccount name). Never secrets, prompts only if `mlflow.logPrompt` is enabled.
- Metrics: duration, attempts, tokens when reported.
- Artifacts: the result file and the raw stream (for example `stream-json`).

Export happens after the run finishes, from the uploaded S3 artifacts, so job pods need no MLflow access.

## Prometheus and Grafana

The chart can create a `ServiceMonitor` (`metrics.serviceMonitor.enabled`, off by default). Metrics are served on `:8443` behind controller-runtime authentication and authorization; the ServiceMonitor uses a bearer token with a `metrics-reader` ClusterRole. A Grafana dashboard JSON is a later deliverable.

## Argo Workflows

A step that creates an AgentTask and waits for it:

```yaml
- name: run-agent
  resource:
    action: create
    setOwnerReference: true
    successCondition: status.phase == Succeeded
    failureCondition: status.phase == Failed
    manifest: |
      apiVersion: switchyard.shawnazar.me/v1alpha1
      kind: AgentTask
      metadata:
        generateName: wf-agent-
      spec:
        route: default-coding
        prompt: "{{inputs.parameters.prompt}}"
        workspace:
          gitURL: https://github.com/example/app.git
          commit: "{{inputs.parameters.sha}}"
```

`status.phase` mirrors the `Succeeded` condition. Outside Argo, `kubectl wait --for=condition=Succeeded agenttask/<name>` does the same.

## Policy engines (Kyverno, Gatekeeper)

Job pods already meet the restricted Pod Security Standard, so common baseline policies pass. Pods carry the label `app.kubernetes.io/managed-by: switchyard`. Example Kyverno policy that enforces a sandbox runtime independently of switchyard's own check:

```yaml
apiVersion: kyverno.io/v1
kind: ClusterPolicy
metadata:
  name: switchyard-require-sandbox
spec:
  validationFailureAction: Enforce
  rules:
    - name: require-runtimeclass
      match:
        any:
          - resources:
              kinds: [Pod]
              selector:
                matchLabels:
                  app.kubernetes.io/managed-by: switchyard
      validate:
        message: switchyard job pods must use a sandbox RuntimeClass.
        pattern:
          spec:
            runtimeClassName: "gvisor | kata-vm-isolation"
```

## Secret managers

switchyard never creates or reads login Secrets ([ADR 0003](adr/0003-controller-never-reads-secrets.md)). They come from the user or a secret manager:

- **External Secrets Operator**: an `ExternalSecret` per login, synced from Vault, AWS, GCP or another store.
- **Infisical operator**: an `InfisicalSecret` per login.
- **Sealed Secrets**: commit the sealed form to Git.

Use one of these rather than hand-made Secrets; hand-made Secrets are a development shortcut. Each produces a plain Secret in every namespace whose runs use the login ([ADR 0006](adr/0006-jobs-run-in-the-run-namespace.md)). The `AgentAccount` in the operator namespace names it through `secretRef`. Grant nobody `get` on Secrets in those namespaces.

## Outbound proxy

Clusters that send egress through an HTTP CONNECT proxy set `jobProxy.httpsProxy` and `jobProxy.noProxy` in the chart (flags `--job-https-proxy` and `--job-no-proxy`). Every container of the job pod gets `HTTPS_PROXY`, `HTTP_PROXY` and `NO_PROXY` in upper and lower case. git in the clone container, the CLI (through the entrypoint) and the uploader's S3 client all honor them. Tasks cannot set or change them.

A CONNECT proxy only opens a TCP tunnel to the host the client names. TLS runs end to end between the CLI and the vendor's API, so the proxy sees the destination host and nothing else. This is not base-URL interception: the CLI still talks to the vendor's own endpoint with its own certificate checks, and [ADR 0001](adr/0001-job-runner-not-proxy.md) holds. A proxy that terminates TLS with its own CA is a different thing and is not supported.

The proxy's allowlist needs:

- the CLI vendor's API host (for Claude Code, `api.anthropic.com`);
- the Git host of each workspace URL;
- the S3 endpoint, unless it is in `noProxy` (in-cluster endpoints usually are, for example `.svc`).

## S3-compatible output

Any S3-compatible store works: AWS S3, MinIO, SeaweedFS. The run's `output.s3` gives the endpoint, bucket, prefix and credentials (as `secretKeyRef`, passed to the job pod only). Path-style addressing is the default (`addressing: Path`); set `VirtualHosted` for stores that need bucket-in-hostname URLs. `region` defaults to `us-east-1` for request signing. The credentials need only `s3:PutObject` on the prefix.

## Cost and usage

Where a CLI emits machine-readable output (Claude Code `stream-json`, Codex JSON events), the entrypoint parses token counts and cost from it and writes a summary the controller copies to `status.usage`. CLIs that report nothing leave the fields empty. Figures are as reported by the CLI, not billing data.

## External schedulers

A scheduler that decides when work starts creates AgentTasks with `held: true` and releases each by patching `held` to false ([ADR 0004](adr/0004-held-runs-external-scheduler.md)). switchyard admits and validates held tasks but never starts them; a released task still waits for a free slot and for its account's cooldown. To decide what to release, read `AgentAccount.status`: `activeRuns`, `cooldownUntil`, `lastQuotaEvent`, `meters` and the `CoolingDown` and `Ready` conditions.

RBAC cannot limit a patch to one field, but CEL makes every spec field except `held` immutable, so `patch` on AgentTasks lets a scheduler change only `held`. A minimal role, bound in each namespace the scheduler releases tasks in:

```yaml
apiVersion: rbac.authorization.k8s.io/v1
kind: Role
metadata:
  name: agenttask-scheduler
  namespace: team-a
rules:
  - apiGroups: [switchyard.shawnazar.me]
    resources: [agenttasks]
    verbs: [get, list, watch, patch]
---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata:
  name: agentaccount-reader
rules:
  - apiGroups: [switchyard.shawnazar.me]
    resources: [agentaccounts]
    verbs: [get, list, watch]
```

Bind `agentaccount-reader` with a RoleBinding in the operator namespace, where AgentAccounts live. Add `create` to the first Role if the scheduler also creates the tasks.
