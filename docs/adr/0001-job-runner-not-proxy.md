# ADR 0001: Job runner, not a model proxy

- Status: Accepted
- Date: 2026-12-11

## Context

There are two ways to spread coding work across several AI subscriptions. One is a proxy: an HTTP endpoint that speaks a model API, receives prompts from any client (for example through `ANTHROPIC_BASE_URL`), and forwards them to whichever account has quota. The other is a job runner: start the official CLI with one login, let it do the task, and pick a different CLI or login for the next task.

A proxy turns a personal subscription into a shared service. That conflicts with provider terms for consumer plans, makes accounts easy to pool across people, and puts every prompt and response through code we maintain. It also has to track API changes for each provider.

## Decision

switchyard is a job runner. It runs each official CLI unmodified, in its own pod, with one login. It exposes no endpoint that answers prompts and does not intercept base URL settings. Routing and fallback happen between runs, never inside a request.

## Consequences

- The CLI behaves as it does on a developer's machine, so its provider's terms and its own safety controls apply as designed.
- Fallback granularity is a whole attempt. A run that hits a limit mid-task restarts on the next CLI from the pinned commit; partial work is kept only as artifacts of the failed attempt.
- We maintain a thin entrypoint per CLI (output capture and quota detection), not a protocol translator.
- Features that need request-level control (per-prompt caching, token-level budgets) are out of scope.
