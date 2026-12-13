# Terms of use and responsible use

switchyard runs software you are licensed to use, with accounts you own. It does not grant access to anything. You are responsible for following the terms of every provider whose CLI you run.

## Bring your own access

You supply your own subscription logins or API keys. Before automating a CLI, read the provider's terms and authentication docs:

| CLI | Provider docs |
|---|---|
| Claude Code | [Legal and compliance](https://code.claude.com/docs/en/legal-and-compliance), [Anthropic consumer terms](https://www.anthropic.com/legal/consumer-terms) |
| OpenAI Codex CLI | [Codex authentication](https://learn.chatgpt.com/docs/auth) |
| Gemini CLI | [Terms of service and privacy](https://geminicli.com/docs/resources/tos-privacy/) |
| GitHub Copilot CLI | [Authenticate Copilot CLI](https://docs.github.com/en/copilot/how-tos/copilot-cli/set-up-copilot-cli/authenticate-copilot-cli) |

Terms change. The links above are where to check; this page is not legal advice and does not summarize what each provider allows.

## Logins are personal

- Each `AgentAccount` has exactly one `owner`, a single person.
- A person has at most one login per CLI. Rotating through several accounts of the same provider to get around its limits is refused at admission.
- Every login a run can fall back to must belong to the same person. Admission rejects routes whose candidates match logins with different owners.
- Never share an account between people, pool accounts across people, or fall back onto someone else's login.
- If several people use one cluster, each person has their own logins and their own routes.

## API keys

API keys are a supported alternative to subscription logins and are often the better fit for automated or team use. An `AgentAccount` can reference a Secret holding an API key in the same way as a subscription token.

## Gemini CLI

Google's Gemini CLI terms restrict third-party use of its OAuth login. Gemini support is marked **pending terms review** in the [roadmap](roadmap.md) and will not ship until that review is done. API key use may be the only path we support.

## Not a proxy

switchyard does not resell, relay or expose model access. There is no endpoint that answers prompts. See [ADR 0001](adr/0001-job-runner-not-proxy.md) and the [comparison with model gateways](comparison.md).

## Trademarks and affiliation

switchyard is not affiliated with or endorsed by Anthropic, OpenAI, Google or GitHub. Claude, Claude Code, Codex, Gemini, GitHub Copilot and other product names are trademarks of their respective owners. They are used here only to describe compatibility. Project resource names, images and charts do not use these trademarks.
