# Comparison: job runner or model proxy?

This page helps you decide whether switchyard fits your case, and where another tool fits better. It compares switchyard with [Kelos](https://github.com/kelos-dev/kelos), [Claude Code Router](https://github.com/musistudio/claude-code-router) and [LiteLLM](https://github.com/BerriAI/litellm). They are different kinds of tool, so the first question is which layer you need.

## Two layers

A **model proxy**, often called a gateway, is an HTTP service in the request path. An agent or application sends model requests to it, and it forwards them to a provider, choosing a model, account or endpoint per request. [Claude Code Router](https://github.com/musistudio/claude-code-router) and [LiteLLM](https://github.com/BerriAI/litellm) are gateways. They can route around a failing account or model, keep credential pools, and report usage per request. Because they sit in the request path, they see prompts and responses.

A **job runner** starts a workload for a task and does not answer model requests. switchyard starts one official AI coding CLI in a hardened Kubernetes Job. [Kelos](https://github.com/kelos-dev/kelos) starts coding-agent Tasks and Sessions on Kubernetes. The agent process talks to its provider directly. The unit of routing and fallback is the run or task, not an individual request.

The distinction matters for credentials, failure handling and isolation:

- A gateway makes one login or pool serve many requests, possibly from many clients. switchyard gives one login to one job and keeps it there. See [ADR 0001](adr/0001-job-runner-not-proxy.md) and [Terms of use](terms.md).
- Gateway fallback can continue a conversation on another model. switchyard fallback restarts the whole task on another CLI or login from the same commit. Partial work stays as artifacts of the failed attempt.
- A gateway translates requests between provider APIs. switchyard does not. The official CLI keeps its own behavior, tools and safety controls.
- A job runner can apply Kubernetes isolation to the agent: a sandbox RuntimeClass, resource limits, network policy and timeouts. A gateway is not responsible for where the agent runs.

## Side by side

| | switchyard | Kelos | Claude Code Router | LiteLLM |
|---|---|---|---|---|
| Kind of tool | Kubernetes job runner | Kubernetes agent framework | Local model gateway | AI gateway and SDK |
| Answers model requests | No | No | Yes | Yes |
| Unit of work | One CLI run | Task, Session or pipeline | One model request | One model request |
| Where the agent runs | Job pod in your cluster | Pod, Job or StatefulSet in your cluster | Beside your client | Beside your application or as a shared service |
| When a login is chosen | Before the run | Before the task or session | Per request | Per request |
| Fallback scope | Next CLI or login, rerunning the attempt | Task and pipeline orchestration, see project docs | Ordered fallback across models or accounts | Retries and fallback across deployments |
| Who talks to the provider | The CLI in the pod | The agent in the pod | The gateway | The gateway |
| Credentials | Login Secret through `secretKeyRef` to one job pod only | Credential Secret referenced by a Task | Provider keys and accounts in the gateway | Provider keys in the gateway, virtual keys for clients |
| Agent output | Entrypoint capture, stored in S3-compatible storage | Task status and logs | Request logs and traces | Request logs, spend and metrics |
| Sandbox | Sandbox RuntimeClass required by default | Kubernetes pod and container settings | Runs where you start it | Runs where you deploy it |

The table describes each project's documented focus. Features change, so check the project pages for current details.

## Choose switchyard when

- You want unattended coding tasks on Kubernetes, each pinned to a Git commit, with results kept in S3-compatible storage.
- You have several logins for the same person and want quota-aware routing, cooldowns and fallback between CLIs.
- You want the official CLI to run unmodified under a sandbox runtime and the restricted Pod Security Standard.
- You want a controller that never reads Secrets, with credentials reaching only the job pod.
- You want an external scheduler to decide when work starts, using `held` runs and `AgentAccount` status.

## Choose Kelos when

- You want a broader Kubernetes framework for coding-agent work: shared workspaces, agent configuration, pipelines, event-driven tasks and interactive sessions.
- You want to define reusable agent environments in Git and run many kinds of workflow from them.
- Interactive Sessions that survive across reconnects are part of your use case.

switchyard borrows patterns from Kelos, including per-CLI environment mapping and stream capture, while keeping a smaller API focused on routing and fallback. See [ADR 0002](adr/0002-build-new-borrow-from-kelos.md).

## Choose Claude Code Router when

- You want one local endpoint for an agent and the ability to switch models, providers or accounts without editing agent configuration.
- You need request-level routing, retries, ordered fallback and request logs while you work on your machine.
- Your work is interactive rather than a series of isolated Kubernetes Jobs.

## Choose LiteLLM when

- You need an OpenAI-compatible gateway for applications, SDKs or many provider APIs.
- You need virtual keys, spend tracking, load balancing, guardrails or per-request observability for a team or platform.
- The routing decision belongs to each model call rather than to a scheduled coding task.

## Can they be combined?

They sit at different layers. A platform might use a request gateway for application traffic and switchyard for unattended coding jobs. switchyard does not depend on either.

switchyard does not put a request proxy inside its jobs. It injects one provider login and lets the official CLI talk to the provider directly, so the provider's terms and the CLI's own controls apply as designed. See [ADR 0001](adr/0001-job-runner-not-proxy.md).

## Links

- switchyard: [repository](https://github.com/shawnazar/switchyard), [design](design.md), [ADR 0001](adr/0001-job-runner-not-proxy.md)
- Kelos: [github.com/kelos-dev/kelos](https://github.com/kelos-dev/kelos)
- Claude Code Router: [github.com/musistudio/claude-code-router](https://github.com/musistudio/claude-code-router), [documentation](https://ccrdesk.top/)
- LiteLLM: [github.com/BerriAI/litellm](https://github.com/BerriAI/litellm), [documentation](https://docs.litellm.ai/)

switchyard is not affiliated with or endorsed by the projects above.
