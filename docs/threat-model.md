# Threat model

Status: design. It describes the intended design in the [ADRs](adr/0001-job-runner-not-proxy.md); it will be updated as code lands. Report gaps privately, see [SECURITY.md](https://github.com/shawnazar/switchyard/blob/main/SECURITY.md).

## What we protect

1. **Logins.** Subscription tokens and API keys. A stolen login spends someone's quota or money and acts as them toward the provider.
2. **Other credentials in a run.** Git credentials for the workspace and S3 credentials for artifacts.
3. **The cluster.** Nodes, other workloads and the Kubernetes API.
4. **Run integrity.** That a result came from the requested commit, CLI and login, and that a run can't move onto another person's login or onto metered billing.

## Actors

| Actor | Trusted for |
|---|---|
| Cluster admin | Installs the operator, creates `AgentAccount`s, labels tenant namespaces, configures the secret manager. Fully trusted. |
| Login owner | The person an `AgentAccount` belongs to. Trusted with their own logins only. |
| Tenant | Anyone who can create `AgentTask`s in a namespace. Trusted to run work against logins allowed in that namespace, nothing else. |
| External scheduler | A service account that may patch `held` on `AgentTask`s. Trusted only to decide when a run starts. |
| Repository content and prompts | **Untrusted.** A README, issue text, code comment or prompt can contain a prompt injection. |
| The AI CLI | Trusted to be the vendor's official, unmodified binary in a digest-pinned image. Its behavior under prompt injection is not trusted. |

## Who can create runs, and with which logins

- Creating an `AgentTask` needs RBAC in its namespace. switchyard adds nothing on top of Kubernetes RBAC for this.
- A run may use a login only if its namespace matches the login's `allowedNamespaces` and its image matches `allowedImages` ([ADR 0006](adr/0006-jobs-run-in-the-run-namespace.md)). This applies to pinned runs too, so naming someone else's `AgentAccount` fails with `AccountNotAllowed`.
- Tenants cannot create or change `AgentAccount`s: they live in the operator namespace. A person has at most one login per CLI ([ADR 0007](adr/0007-one-login-per-owner-and-cli.md)).
- **Residual risk:** anyone who can create pods or read Secrets in a namespace that holds a login can reach that login without switchyard. Keep a person's logins only in namespaces that person controls, and grant nobody `get` on Secrets there.
- **Secrets named by a task:** an AgentTask can reference Secrets for its prompt, Git and S3 credentials. Only names listed in the Namespace annotation `switchyard.shawnazar.me/allowed-secrets` are admitted, so creating AgentTasks does not grant reach to other Secrets ([ADR 0012](adr/0012-task-secret-allowlist.md)). Never list a login Secret there.

## What a malicious repository or prompt can reach

Assume the agent inside a job does whatever an injection tells it, within the tools it is allowed.

It **can**:

- read and change the workspace, and so the `patch.diff`, `result.json` and stream it produces;
- read the login token in the CLI container's environment, if it can run a command that reads its own process environment despite the subprocess scrub;
- use its network egress, which by default reaches the provider API and whatever else egress policy allows.

It **cannot**, by design ([ADR 0008](adr/0008-job-pod-shape-and-credential-separation.md)):

- read Git or S3 credentials: they live in other containers;
- write anywhere in S3 except its own run's artifacts, which the upload container writes;
- push to Git or call other services through switchyard: the runner only produces a patch;
- switch the run to metered billing or another provider: provider and billing variables are refused at admission, and repository settings are not loaded (`--setting-sources user`);
- talk to the Kubernetes API with a credential: no ServiceAccount token is mounted.

**Mitigations for the remaining reach:** a sandbox runtime between the pod and the node kernel ([ADR 0005](adr/0005-sandbox-required-by-default.md)), restricted pod security, a read-only root filesystem, default-deny egress with an allowlist, and treating every artifact as untrusted input to whatever consumes it next.

## Keeping tokens out of status, Events and logs

The controller never holds a login, but text from a job pod reaches it: the CLI container's report quotes the CLI's own errors, and a misbehaving tool or a prompt injection can make the CLI print a token. `internal/redact` replaces credential-shaped strings (provider and Git host tokens, AWS key ids, JWTs, `Authorization` values, `key=value` secrets, URL credentials, and long opaque strings other than hex) with `[REDACTED]`:

- in each container, before a report or upload error is written to the termination message or the pod log;
- in the controller, again, before a message reaches the task's status, conditions, Events or logs, since a container can ignore the contract. A quota meter whose kind looks like a credential becomes `unknown`.

Tests run a fake CLI that prints a token in its error, and feed the controller a report that bypasses the container's redaction; neither token appears in status, Events, account state or controller logs. The CLI's own output (`stream.jsonl`, `result.json`, the patch) is the task's artifact and is not redacted: it goes only to the task's bucket. Traces arrive in v0.3 and will carry only switchyard's own attributes.

## What a stolen login allows

A login token lets its holder use that person's subscription or API key until it is revoked: spend quota, run prompts as them, and possibly reach account details the provider exposes to that token.

Limits switchyard adds: the token is only in one container of a short-lived pod; subprocesses started by the CLI don't receive it; it never appears in status, Events, logs, traces or exported metadata (redaction tests enforce this). Owners should prefer tokens that can be revoked individually and should rotate on any suspicion, see the leaked-secret runbook in SECURITY.md.

## What the controller can and cannot do

It **can**: read and update switchyard resources, create and delete Jobs and Leases, and read Pods and Jobs in tenant namespaces it is bound to.

It **cannot**: get, list or watch Secrets anywhere, not even their metadata ([ADR 0003](adr/0003-controller-never-reads-secrets.md)); exec into pods; create pods outside Jobs it owns.

A compromised controller could start Jobs with logins already placed in tenant namespaces, within the `allowedNamespaces` and `allowedImages` rules. It could not read a token directly, but a Job it creates with a malicious image could. Mitigations: `allowedImages` limits which images receive a token, images are pinned by digest, and per-namespace admission policy (for example Kyverno requiring signed images) applies to Jobs the controller creates.

## Running without a sandbox

With `sandbox.required: false`, only ordinary container isolation separates an injected agent from the node kernel. A prompt injection plus a container escape reaches the node and everything on it. The run carries an `Unsandboxed` condition and Event. Use this only for development clusters that hold nothing you care about.

## Supply chain

- Images are referenced by digest. Releases are signed keylessly with SLSA provenance and an SBOM.
- CI runs only on GitHub-hosted runners, with read-only tokens by default, SHA-pinned actions, an Actions allowlist, workflow linting, and secret scanning. Workflows from outside contributors need approval.
- Real logins are never used in CI.

## Out of scope

- Vulnerabilities in the AI CLIs or provider services. Report those to the vendor.
- A malicious cluster admin.
- Provider-side account security (2FA, session management).
