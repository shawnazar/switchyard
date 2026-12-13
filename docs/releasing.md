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

The signed release pipeline ([#37](https://github.com/shawnazar/switchyard/issues/37)) tags, builds, signs and publishes. Publishing needs the maintainer's approval in the `release` environment. No long-lived signing keys exist: signing is keyless.
