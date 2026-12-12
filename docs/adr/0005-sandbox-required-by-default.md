# ADR 0005: Sandbox runtime required by default, explicit opt-out

- Status: Accepted
- Date: 2026-12-11

## Context

Every switchyard job runs an AI agent over repository content that may be untrusted, with network access to its provider and permission to run tools such as a shell. A prompt injection in a README or issue can make the agent run arbitrary commands. Ordinary container isolation shares the node kernel, so a container escape from that point reaches the node.

Sandboxed runtimes (gVisor, Kata) add a kernel boundary. They are available on many platforms but not all: kind and some managed clusters have none.

## Decision

- Job pods use a sandbox RuntimeClass by default. `sandbox.runtimeClassName` defaults to `gvisor`; Kata or any other RuntimeClass can be named instead, globally or per route or run.
- `sandbox.required` defaults to `true`. A run that would start without a sandbox runtime is refused with `Admitted=False`, reason `SandboxRequired`.
- Opting out takes an explicit `sandbox.required: false`. Runs then start under the default runtime and get an `Unsandboxed` warning condition and Event. The docs state the risk plainly.
- switchyard does not install or verify the runtime itself; it only sets `runtimeClassName`. A missing RuntimeClass shows up as a pod admission error on the Job.

## Consequences

- Secure out of the box on clusters that have a sandbox runtime.
- First-time users on kind will hit `SandboxRequired` and must opt out on purpose. The quick start says how.
- Some workloads behave differently under gVisor (syscall coverage, performance). Per-route overrides let users pick Kata or opt out for a specific route.
- See [integrations](../integrations.md#sandbox-runtimes) for where runtimes are available.
