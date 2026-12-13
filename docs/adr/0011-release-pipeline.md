# ADR 0011: Release pipeline: buildx from the Dockerfile, keyless signing, GitHub attestations

- Status: Accepted
- Date: 2026-12-12

## Context

Issue #37 asked for a signed release pipeline: multi-arch images by digest, an SBOM, provenance, keyless signing, the Helm chart as a signed OCI artifact, publishing only after maintainer approval, and no long-lived secrets. It suggested release-please, GoReleaser and ko.

switchyard ships container images and a chart, not downloadable binaries. Its images already build from one Dockerfile that CI, the chart test and the kind e2e use, and the clone image needs a base with git. The repository allows only GitHub-owned and verified actions, and the `release-tags` ruleset lets only maintainers create `v*` tags. GitHub Actions may not open pull requests in this repository.

## Decision

- **Trigger.** A maintainer pushes a `v*` tag on a commit on `main`. The release job runs in the `release` environment, which requires the maintainer's approval and accepts only `v*` tags. Write permissions (`contents`, `packages`, `id-token`, `attestations`) exist only in that job.
- **Images.** `docker buildx` builds every Dockerfile target for `linux/amd64` and `linux/arm64` and pushes it to `ghcr.io/shawnazar`. The builder stage runs on the build platform and cross-compiles, so no emulation is needed for Go. BuildKit attaches an SPDX SBOM and SLSA provenance (`mode=max`) to each image.
- **Signing and attestations.** `cosign sign` signs each image digest keylessly with the job's OIDC identity. `actions/attest-build-provenance` adds a GitHub artifact attestation for each image and pushes it to the registry. The job then verifies every published digest with `cosign verify` (identity pinned to `release.yml` at the tag) and `gh attestation verify` before it creates the GitHub release.
- **Chart.** The released image digests are written into `values.yaml` (`hack/set-chart-digests.py`, which fails on any unexpected shape), the chart is packaged with the tag's version, pushed to `oci://ghcr.io/shawnazar/charts`, signed and attested the same way.
- **Versions and notes.** The tag is the version. Release notes are generated from the merged pull requests, whose titles follow Conventional Commits. A tag with a `-` (such as `v0.1.0-rc.1`) is a pre-release.
- **Not now.** GoReleaser and ko: no binaries to publish, and a second build path would drift from the Dockerfile that the tests use. release-please: it needs Actions to open pull requests, a repository setting that is off; it can be added later without changing the release job.
- **Dry run.** Pull requests that change the Dockerfile, the chart or the release workflow build every image for both platforms and package the chart, with no credentials.

## Consequences

- No signing keys or registry tokens exist outside a run: signing is keyless and the registry login uses the job's `GITHUB_TOKEN`.
- Users verify a release with `cosign verify` and `gh attestation verify` against the digests listed on the GitHub release ([Releasing](../releasing.md)).
- SLSA build level 3 would need the build to run in a reusable workflow isolated from the calling one; this pipeline aims at level 2 provenance and can move the build into a reusable workflow later.
- Update, 2026-12-12: the setting is on, and release-please now keeps a release PR with `CHANGELOG.md` and the chart versions (#104). It still never tags or publishes.
