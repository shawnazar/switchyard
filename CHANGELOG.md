# Changelog

## 1.0.0 (2026-12-13)


### Features

* admission policies for accounts and switchyard Jobs ([#94](https://github.com/shawnazar/switchyard/issues/94)) ([1654557](https://github.com/shawnazar/switchyard/commit/1654557c5cfd0ff3064ac67419f690958b1c7e70)), closes [#33](https://github.com/shawnazar/switchyard/issues/33)
* Claude Code entrypoint ([#89](https://github.com/shawnazar/switchyard/issues/89)) ([a536f20](https://github.com/shawnazar/switchyard/commit/a536f202bb2a328d70948cd85056e3eaea4b93bb))
* clone init container with commit check ([#88](https://github.com/shawnazar/switchyard/issues/88)) ([aed5899](https://github.com/shawnazar/switchyard/commit/aed58997a51a437825c00fcfe7b585fbd401c557)), closes [#27](https://github.com/shawnazar/switchyard/issues/27)
* hardened Job builder with golden-file tests ([#87](https://github.com/shawnazar/switchyard/issues/87)) ([60ad50c](https://github.com/shawnazar/switchyard/commit/60ad50ce0514bdbbf749e0607cf01ddc3c2ae7e4)), closes [#26](https://github.com/shawnazar/switchyard/issues/26)
* Helm chart with least-privilege RBAC and tenant namespaces ([#95](https://github.com/shawnazar/switchyard/issues/95)) ([ccd53a4](https://github.com/shawnazar/switchyard/commit/ccd53a46e6f6688b3cd119f45a31addc8c375b67))
* Lease-based slots per AgentAccount ([#86](https://github.com/shawnazar/switchyard/issues/86)) ([67f473d](https://github.com/shawnazar/switchyard/commit/67f473da26b761b3a7c57bce1b86bb7c63549db5)), closes [#25](https://github.com/shawnazar/switchyard/issues/25)
* operator skeleton with AgentTask and AgentAccount types ([#74](https://github.com/shawnazar/switchyard/issues/74)) ([a8fb91f](https://github.com/shawnazar/switchyard/commit/a8fb91f1ecc15b8cedfcdec84d4aaf2bcc590cc3))
* outbound HTTP CONNECT proxy for job pods ([#110](https://github.com/shawnazar/switchyard/issues/110)) ([80ffa4e](https://github.com/shawnazar/switchyard/commit/80ffa4e0adbc5f36e31a0262bb2d65fb7d71cde9)), closes [#109](https://github.com/shawnazar/switchyard/issues/109)
* quota detection as versioned rules with fixtures ([#91](https://github.com/shawnazar/switchyard/issues/91)) ([63f421a](https://github.com/shawnazar/switchyard/commit/63f421a4c84e149d73e14d65ab9ba3f998a48e38))
* S3 uploader sidecar ([#92](https://github.com/shawnazar/switchyard/issues/92)) ([7a05bb7](https://github.com/shawnazar/switchyard/commit/7a05bb7ad757cfabea1ade7e42e6fa4bfd83f47a))
* task reconciler with held runs, account state, status and results ([#93](https://github.com/shawnazar/switchyard/issues/93)) ([18dcb82](https://github.com/shawnazar/switchyard/commit/18dcb82f4a9c04b3b1f933387f6da893edfe5c86)), closes [#31](https://github.com/shawnazar/switchyard/issues/31)


### Bug Fixes

* admit only Secrets a task's Namespace allows ([#111](https://github.com/shawnazar/switchyard/issues/111)) ([802470c](https://github.com/shawnazar/switchyard/commit/802470cd8d807448c8c4efec537a582648552ece)), closes [#108](https://github.com/shawnazar/switchyard/issues/108)
* **deps:** update k8s.io/utils digest to 0fdc4ec ([#84](https://github.com/shawnazar/switchyard/issues/84)) ([65e09e4](https://github.com/shawnazar/switchyard/commit/65e09e4f07f0f2fb682c01bac4956895dcf09a88))
* **deps:** update kubernetes monorepo to v0.37.4 ([#77](https://github.com/shawnazar/switchyard/issues/77)) ([bd2d899](https://github.com/shawnazar/switchyard/commit/bd2d899abfd14878c53eaa539bfbde46526d43ad))
* **deps:** update module github.com/onsi/ginkgo/v2 to v2.37.0 ([#85](https://github.com/shawnazar/switchyard/issues/85)) ([cd12cd6](https://github.com/shawnazar/switchyard/commit/cd12cd6bb58b67468d3c17ced805bef62a2155c7))
* **deps:** update module github.com/onsi/gomega to v1.45.0 ([#90](https://github.com/shawnazar/switchyard/issues/90)) ([947aa17](https://github.com/shawnazar/switchyard/commit/947aa17c1a3d20e35f1a0c2692c495e5a87924bc))
* send an attempt's finish Event only after its status is written ([#103](https://github.com/shawnazar/switchyard/issues/103)) ([1051806](https://github.com/shawnazar/switchyard/commit/10518066396d10bc761a3bc51937c12a26d213e5)), closes [#100](https://github.com/shawnazar/switchyard/issues/100)
