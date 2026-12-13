# switchyard

Kubernetes operator and Helm chart that runs official AI coding CLIs as hardened Jobs on the user's own logins, routes each task to a CLI with quota left, and falls back on usage limits. Pre-alpha, working toward v0.1: Claude Code in pinned mode, with the task and account reconcilers, Job builder, runner images, admission policies and Helm chart in place.

## Contract (do not break)

- **Job runner, not a proxy.** No endpoint answers prompts, no base-URL interception, CLIs run unmodified. ADR 0001.
- **Controller never reads Secrets.** No get/list/watch on Secrets in RBAC; job pods get logins only via env `secretKeyRef`; no Secret volumes; never copy Secrets. ADR 0003.
- **Logins are personal.** One owner per AgentAccount; a route never mixes owners; never fall back onto another person's login.
- **Sandbox by default.** `sandbox.required: true`; opting out is explicit and flagged `Unsandboxed`. ADR 0005.
- **No vendor trademarks in names** of resources, images, charts or binaries. Product names appear only to describe compatibility.
- **Terms:** users follow each provider's terms. Links in `docs/terms.md`; keep them current.

## Conventions

- Conventional commits; every commit signed off (`git commit -s`, DCO).
- One issue, one branch, one PR. Branches `feat/…`, `fix/…`, `docs/…`, `chore/…`.
- Design changes need an ADR in `docs/adr/` (next number, status Proposed until merged).
- Update docs in the same PR as the behavior change.
- Workflows run only on GitHub-hosted runners (`ubuntu-*`, `macos-*`, `windows-*`), never self-hosted: this repo is public and fork PRs run untrusted code. `hack/check-runners.sh` enforces it in CI.
- Pin every version. GitHub Actions pinned to full commit SHAs with a `# vX.Y.Z` comment. Images by digest.
- No em dashes in any file. Plain, concise English.
- API group `switchyard.shawnazar.me` (ADR 0009). Project labels, annotations and finalizers use the same prefix.

## Testing

- Docs: `mkdocs build --strict` (see `.github/workflows/docs.yml` for pinned versions).
- Go: `make test` (envtest, includes CRD validation tests), `make lint` (golangci-lint with kube-api-linter and logcheck), and `make manifests generate` must leave no diff.
- E2e: `make quickstart` (kind, local registry, fake CLI, SeaweedFS) then `make e2e` (Chainsaw, `test/e2e`). kind has no sandbox runtime, so it sets `sandbox.required: false`. CI runs the same in the e2e workflow. Real logins never run in CI.
- API types live in `api/v1alpha1/`; they are authoritative over `docs/api.md`. Validation is CEL in kubebuilder markers, tested in `internal/controller/validation_test.go`.

## Where things live

- `docs/design.md`: architecture, routing, Leases, Jobs, security.
- `docs/api.md`: CRD sketch. `docs/integrations.md`: sandbox, OTel, MLflow, Argo, policy, secrets, S3.
- `docs/adr/`: decisions. `docs/roadmap.md`: milestones. `docs/install.md`: the chart.
- `charts/switchyard`: Helm chart. Its CRD and policy templates are generated from `config/` by `hack/sync-chart.sh` (run by `make manifests`); its README by `make helm-docs`. CI runs `ct lint` and `ct install` on kind.
