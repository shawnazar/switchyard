# CLI images

An AgentTask's `spec.image` is the image for the job pod's `cli` container. It holds the official CLI, unmodified, plus switchyard's entrypoint. switchyard does not redistribute any CLI: you build this image yourself, from the vendor's own release, under the vendor's terms (see [Terms of use](terms.md)).

## What the image needs

- The CLI, installed from the vendor's release and pinned to a version.
- `git`, which the entrypoint uses to build `patch.diff`.
- switchyard's entrypoint as the image's `ENTRYPOINT`. The job builder sets no command, so the image's entrypoint is what runs.
- It must run as a non-root user on a read-only root filesystem. `HOME` (`/home/agent`), `/tmp`, the workspace and the output directory are writable emptyDirs.

## Example: Claude Code

Replace each `REPLACE_ME` with a real digest or version, and pin everything.

```dockerfile
FROM docker.io/library/node:24-bookworm-slim@sha256:REPLACE_ME

# git for the patch; ca-certificates for HTTPS.
RUN apt-get update \
 && apt-get install -y --no-install-recommends git ca-certificates \
 && rm -rf /var/lib/apt/lists/*

# The official CLI, unmodified, pinned to one version.
RUN npm install -g @anthropic-ai/claude-code@REPLACE_ME

COPY --from=ghcr.io/shawnazar/switchyard-entrypoint@sha256:REPLACE_ME /entrypoint /usr/local/bin/switchyard-entrypoint

USER 65532:65532
ENTRYPOINT ["/usr/local/bin/switchyard-entrypoint"]
```

Push it to your registry and reference it by digest in `spec.image`. If the AgentAccount sets `allowedImages`, the image must match one of its prefixes.

## What the entrypoint does

For Claude Code it runs:

```text
claude --print --output-format stream-json --verbose \
  --setting-sources user --permission-mode MODE --no-session-persistence \
  [--model M] [--effort E] [--max-turns N] [--max-budget-usd B] \
  [--allowedTools=T ...] [--disallowedTools=T ...]
```

- **Prompt:** goes to the CLI's stdin.
- **Repository settings:** `--setting-sources user` keeps the repository's `.claude` settings from loading.
- **Permissions:** `settings.permissionMode` picks how tool calls that would ask for approval are handled, since nobody is there to answer:

  | `permissionMode` | CLI flag | Effect |
  |---|---|---|
  | `BypassPermissions` (default) | `bypassPermissions` | every call runs; the single-use, sandboxed pod is the boundary |
  | `AcceptEdits` | `acceptEdits` | file edits run; other calls that would ask are denied |
  | `DontAsk` | `dontAsk` | every call that would ask is denied; `allowedTools` grants more |

  The default relies on the pod's containment: a sandbox RuntimeClass, restricted pod security, no service account token, egress limits, and only this task's workspace and login. Choose `DontAsk` on clusters without a sandbox if a task does not need to run commands.
- **Environment:** the CLI gets only `CLAUDE_CODE_OAUTH_TOKEN`, `HOME`, `TMPDIR`, `PATH`, `TRACEPARENT` and `OTEL_*`. It also gets `CLAUDE_CODE_SUBPROCESS_ENV_SCRUB=1`, `DISABLE_AUTOUPDATER=1` and `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`. API key and base URL variables never reach it. In print mode an API key would otherwise take precedence over the subscription login.
- **Timeout:** the CLI runs in its own process group. At `settings.timeoutSeconds` the whole group gets SIGTERM, then SIGKILL 10 seconds later. The result is `Timeout` (exit 124).
- **Artifacts:** it writes `stream.jsonl` (the raw stream), `result.json` (the final result event) and `patch.diff`.
- **The patch:** it is built after the process group is gone, in a fresh git directory that reads only the original objects. A filter, hook or fsmonitor command the agent planted in the workspace's `.git` never runs. Over 10 MiB, the result is `PatchTooLarge`.
- **Usage limits:** a `rate_limit_event` with status `rejected`, or an error result whose text says a usage limit was hit, gives `QuotaExhausted` (exit 75). The reset time and the meters (by `rateLimitType`) go in the termination message. The rules are in `internal/quota/rules/claude-code.yaml`.
