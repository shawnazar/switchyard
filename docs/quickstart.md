# Quickstart on kind

Run switchyard on your laptop in about five minutes, with no subscription and no sandbox runtime. A fake CLI stands in for Claude Code: it calls no provider, needs no login, and does what its prompt says (`fakecli-mode: succeed` or `fakecli-mode: quota`).

These are the steps the e2e test runs in CI (`test/e2e/quickstart`).

You need Docker (or Podman), [kind](https://kind.sigs.k8s.io/), Helm 4, kubectl and Go.

## Start

```sh
make quickstart
```

`hack/quickstart.sh up` creates:

- a kind cluster `switchyard-quickstart` and a local registry on `localhost:5001`, so every image is pinned by digest as in production;
- switchyard from the Helm chart, with `sandbox.required=false` because kind has no sandbox runtime. Tasks carry an `Unsandboxed` warning;
- an S3-compatible store (SeaweedFS) with credentials generated for this cluster only;
- namespace `team-a`, owned by `alice`, and her `AgentAccount` `alice-claude-code`. Its login Secret holds a placeholder.

It writes two tasks to `_quickstart/`.

## A held task, released

```sh
kubectl apply -f _quickstart/task-succeed.yaml
kubectl -n team-a get agenttask todos-succeed        # PHASE Held: nothing runs yet
```

A held task waits for an external scheduler. Release it yourself:

```sh
kubectl -n team-a patch agenttask todos-succeed --type merge -p '{"spec":{"held":false}}'
kubectl -n team-a get agenttask todos-succeed -w     # Pending, Running, Succeeded
kubectl -n team-a get agenttask todos-succeed -o jsonpath='{.status.artifacts}'
```

The Job cloned switchyard's first commit, ran the fake CLI, and uploaded `result.json`, `stream.jsonl` and `patch.diff` under `s3://runs/team-a/`.

## A usage limit

```sh
kubectl apply -f _quickstart/task-quota.yaml
kubectl -n team-a patch agenttask todos-quota --type merge -p '{"spec":{"held":false}}'
kubectl -n team-a get agenttask todos-quota          # Failed, result QuotaExhausted
kubectl -n switchyard-system get agentaccount alice-claude-code -o yaml
```

The account now shows `CoolingDown` and `cooldownUntil`. New tasks on it wait (`Scheduled=False`, reason `CoolingDown`) until the reset time the CLI reported. v0.1 detects the limit only; falling back to another CLI arrives with routes in v0.2.

## Run the test, clean up

```sh
make e2e              # the same steps, as a Chainsaw test
make quickstart-down  # delete the cluster and the registry
```

Use `CONTAINER_TOOL=podman KIND_EXPERIMENTAL_PROVIDER=podman make quickstart` with Podman.

## Next

For a real cluster, install the chart with a sandbox runtime ([Install](install.md)), give each person one `AgentAccount` per CLI, and place login Secrets with your secret manager. Real-login runs are never part of CI.
