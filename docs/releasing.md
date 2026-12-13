# Releasing

Releases happen when they are ready, not on a schedule ([governance](https://github.com/shawnazar/switchyard/blob/main/GOVERNANCE.md)). Every release is built and signed by CI; nothing is built on a laptop.

## Release levels

| Level | Tag | Meaning |
|---|---|---|
| Pre-release | `v0.1.0-rc.1` | CI green on the release commit, including the kind e2e. Not yet run on a real cluster. |
| Release | `v0.1.0` | Everything a pre-release needs, plus the dogfooding gate below. |

A release is called stable only after the maintainer has run it on a real cluster with a sandbox runtime. kind proves the wiring; it has no sandbox and the CLI is fake. The dogfooding gate is what stands between a pre-release and a release.

## Release criteria

A release candidate becomes a release when all of these hold:

- **CI.** Every required check is green on the release commit: lint, unit and envtest, CodeQL, govulncheck, chart lint and install, the kind e2e, workflow lint, gitleaks.
- **No open release blockers.** Issues labelled `release-blocker` for the milestone are closed.
- **Docs match behavior.** `docs/api.md`, `docs/install.md` and the chart README describe what the release does. Anything that changed for users is in the changelog.
- **Supply chain.** Images are multi-arch and referenced by digest, signed with cosign keyless signing, and carry an SPDX SBOM and a GitHub build provenance attestation. The Helm chart is a signed OCI artifact. `cosign verify` and `gh attestation verify` pass against the published digests.
- **Dogfooding.** The maintainer has run the release candidate on a real cluster with a sandbox runtime (`sandbox.required: true`), with real logins, for real work, and recorded the result on the release issue:
  - the chart installs and upgrades from the previous release without manual steps;
  - a held task is released by an external scheduler and succeeds, with results in the bucket;
  - a usage limit is detected and the account cools down until the reported reset;
  - no token appears in task status, Events, account status or controller logs;
  - uninstall keeps the CRDs, and reinstall picks up existing tasks and accounts.

## Checklist

Copy this into the release issue.

```markdown
- [ ] Milestone issues closed or moved; no open `release-blocker`
- [ ] Changelog reviewed (release PR)
- [ ] Docs updated: api.md, install.md, chart README, roadmap
- [ ] Release candidate tagged by the release workflow; CI green
- [ ] Signatures, SBOM and attestations verify against the published digests
- [ ] Dogfooding on a real cluster with a sandbox runtime:
  - [ ] install and upgrade from the previous release
  - [ ] held task released by the scheduler, succeeded, artifacts in the bucket
  - [ ] usage limit detected, account cooled down
  - [ ] no token in status, Events or logs
  - [ ] uninstall keeps CRDs; reinstall adopts existing objects
- [ ] Release approved in the `release` environment
- [ ] Announcement: release notes link the docs and any breaking changes
```

## How a release is cut

The release workflow (`.github/workflows/release.yml`, [ADR 0011](adr/0011-release-pipeline.md)) does the work; the maintainer only tags and approves.

1. Merge everything for the release to `main` and check the criteria above. Then merge the open **release PR** that release-please keeps up to date (`.github/workflows/release-please.yml`): it sets `CHANGELOG.md` and the chart's `version` and `appVersion`. A pull request opened by Actions does not start CI on its own, so close and reopen it (or push to it) to run the checks before merging. For a pre-release, tag before merging the release PR.
2. Tag the commit on `main`, for example `git tag -s v0.1.0-rc.1 && git push origin v0.1.0-rc.1`. Only maintainers can create `v*` tags.
3. Approve the run in the `release` environment. The job builds every image for `linux/amd64` and `linux/arm64`, pushes them to `ghcr.io/shawnazar`, signs them with cosign keyless signing, attaches SBOM and provenance, pins the digests into the chart, pushes the chart to `oci://ghcr.io/shawnazar/charts/switchyard`, signs it, verifies everything it published, and creates the GitHub release with the list of digests. A tag with a `-` is a pre-release.

No signing keys or registry tokens exist outside a run.

## Verifying a release

Every image and the chart can be checked against the digests on the GitHub release:

```sh
ref=ghcr.io/shawnazar/switchyard@sha256:REPLACE_ME
cosign verify "$ref" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  --certificate-identity https://github.com/shawnazar/switchyard/.github/workflows/release.yml@refs/tags/v0.1.0
gh attestation verify "oci://$ref" --repo shawnazar/switchyard
```

The same works for `switchyard-clone`, `switchyard-uploader`, `switchyard-entrypoint`, `switchyard-fakecli` and `charts/switchyard`.
