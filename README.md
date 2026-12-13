# switchyard

[![License](https://img.shields.io/github/license/shawnazar/switchyard)](LICENSE)
[![OpenSSF Scorecard](https://api.scorecard.dev/projects/github.com/shawnazar/switchyard/badge)](https://scorecard.dev/viewer/?uri=github.com/shawnazar/switchyard)

Kubernetes operator that runs official AI coding CLIs as jobs on your own subscriptions, routes each task to a CLI with quota left, and falls back when one hits its limit.

> **Status: pre-alpha.** The operator skeleton and the `v1alpha1` API types exist; nothing runs jobs yet. v0.1 (pinned Claude Code runs) is in progress, see the [roadmap](docs/roadmap.md). Feedback on the design is welcome in [Discussions](https://github.com/shawnazar/switchyard/discussions).

Documentation: <https://shawnazar.github.io/switchyard>

## What it does

switchyard is an operator and Helm chart. You describe a coding task as an `AgentTask` resource: a prompt, a Git commit to work on, and either a route or an explicit CLI. switchyard then:

1. Picks a CLI and a login that has quota left (Claude Code, OpenAI Codex CLI, GitHub Copilot CLI; Gemini CLI pending terms review).
2. Runs that CLI, unmodified, as a hardened Kubernetes Job under a sandboxed runtime (gVisor by default, Kata or another RuntimeClass also works) with your login injected as an environment variable. Running without a sandbox takes an explicit opt-out.
3. If the CLI reports its usage limit, marks that login as cooling down until its reset time and retries the task on the next candidate.
4. Stores the result and the raw output stream in S3-compatible storage and records usage on the resource status.

## What it is not

switchyard is a **job runner, not a model proxy**. It exposes no endpoint that answers prompts, does not intercept `ANTHROPIC_BASE_URL` or similar settings, and does not modify the CLIs. Each run is the official CLI doing what it would do on your laptop, inside a locked-down pod. See [ADR 0001](docs/adr/0001-job-runner-not-proxy.md) and the [comparison with Kelos, Claude Code Router and LiteLLM](docs/comparison.md).

Non-goals:

- **No model proxy.** Nothing answers prompts like an API.
- **No web UI.** switchyard is driven through Kubernetes resources and tools you already use.
- **No account sharing.** Logins are personal; switchyard never pools accounts across people or falls back onto someone else's login.
- **No running CLIs outside Kubernetes.** Every run is a Kubernetes Job.

**No phone-home.** switchyard sends no telemetry, usage data or crash reports anywhere. Traces, metrics and MLflow exports happen only when you configure an endpoint, and go only to that endpoint.

## How it works

```mermaid
flowchart LR
  user[AgentTask] --> ctrl[switchyard controller]
  route[AgentRoute] --> ctrl
  login[AgentAccount status: cooldown, active runs] --> ctrl
  ctrl -->|Lease per login slot| lease[(Leases)]
  ctrl -->|creates| job[Job: official CLI]
  secret[(Secret)] -. env secretKeyRef .-> job
  job -->|exit 75: quota hit| ctrl
  ctrl -->|fallback| job2[Job: next CLI]
  job --> s3[(S3 output)]
  job2 --> s3
```

The controller never reads Secrets. Only the job pod receives a login, through an environment variable that references the Secret. See [ADR 0003](docs/adr/0003-controller-never-reads-secrets.md). The [threat model](docs/threat-model.md) covers what a malicious repository, a stolen login or a compromised controller can reach.

If you already run your own queue, set `held: true` on a run and switchyard waits until your scheduler releases it. `AgentAccount` status exposes cooldowns and active runs so the scheduler can decide. See [ADR 0004](docs/adr/0004-held-runs-external-scheduler.md).

## Try it

`make quickstart` runs switchyard on kind with a fake CLI: no subscription, about five minutes. See the [quickstart](docs/quickstart.md); [install](docs/install.md) covers real clusters.

## Responsible use

- **Bring your own access.** You use your own subscriptions or API keys and must follow each provider's terms. Read them before you automate anything: [Claude Code legal and compliance](https://code.claude.com/docs/en/legal-and-compliance), [Anthropic consumer terms](https://www.anthropic.com/legal/consumer-terms), [OpenAI Codex auth](https://learn.chatgpt.com/docs/auth), [Gemini CLI terms and privacy](https://geminicli.com/docs/resources/tos-privacy/), [GitHub Copilot CLI authentication](https://docs.github.com/en/copilot/how-tos/copilot-cli/set-up-copilot-cli/authenticate-copilot-cli).
- **One person per pool.** Every login a run can fall back to must belong to the same person. Never share or pool accounts across people, and never fall back onto someone else's login.
- **API keys are supported** as an alternative to subscription logins.

More detail in [docs/terms.md](docs/terms.md).

**Disclaimer.** switchyard is not affiliated with or endorsed by Anthropic, OpenAI, Google or GitHub. Claude, Codex, Gemini, Copilot and other product names are trademarks of their owners and are used only to describe compatibility.

## Support

switchyard is a side project maintained on a best-effort basis. There is no promised response time for issues, questions or pull requests, except security reports (see [SECURITY.md](SECURITY.md)). Releases ship when they are ready. Questions go to [Discussions](https://github.com/shawnazar/switchyard/discussions). See [GOVERNANCE.md](GOVERNANCE.md#expectations).

## Who maintains it

switchyard is built and maintained by [Shawn Azar](https://shawnazar.me). For paid work, such as help running switchyard, custom integrations or other engineering, reach out through [High Country Codes](https://highcountry.codes), Shawn's consultancy. Questions about the project itself belong in [Discussions](https://github.com/shawnazar/switchyard/discussions) or issues.

## Contributing

Read [CONTRIBUTING.md](CONTRIBUTING.md). Commits need a DCO sign-off. Design changes go through an ADR in [docs/adr](docs/adr). Security issues: see [SECURITY.md](SECURITY.md).

## License

[Apache-2.0](LICENSE)
