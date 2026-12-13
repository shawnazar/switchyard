# switchyard

Kubernetes operator that runs official AI coding CLIs as jobs on your own subscriptions, routes each task to a CLI with quota left, and falls back when one hits its limit.

!!! note "Pre-alpha"
    The operator skeleton and API types exist; nothing runs jobs yet. These pages describe the intended design. Comments are welcome in [GitHub Discussions](https://github.com/shawnazar/switchyard/discussions).

## In one paragraph

You create an `AgentTask`: a prompt, a pinned Git commit, and a route. switchyard picks a login with quota left, runs the official CLI unmodified in a hardened Job, and stores the result in S3-compatible storage. If the CLI reports its usage limit, that login cools down until its reset time and the run moves to the next CLI. It is a job runner, not a model proxy, and the controller never reads your credentials.

## Start here

- [Design](design.md): goals, architecture, routing, concurrency, security.
- [Comparison: runner vs proxy](comparison.md): how switchyard differs from Kelos, Claude Code Router and LiteLLM.
- [API reference](api.md): `AgentTask`, `AgentRoute`, `AgentAccount` with examples.
- [Integrations](integrations.md): sandbox runtimes (gVisor, Kata), OpenTelemetry, MLflow, Prometheus, Argo Workflows, policy engines, secret managers, S3.
- [Terms of use](terms.md): bring your own access, logins are personal.
- [Roadmap](roadmap.md).
- Architecture decisions: [ADR 0001](adr/0001-job-runner-not-proxy.md), [0002](adr/0002-build-new-borrow-from-kelos.md), [0003](adr/0003-controller-never-reads-secrets.md), [0004](adr/0004-held-runs-external-scheduler.md), [0005](adr/0005-sandbox-required-by-default.md).

switchyard is not affiliated with or endorsed by Anthropic, OpenAI, Google or GitHub.
