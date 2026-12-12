# API stability

switchyard's API is `switchyard.shawnazar.me/v1alpha1` ([ADR 0009](adr/0009-api-group.md)). This page says how it may change and what you can rely on.

## v1alpha1: may change

`v1alpha1` is for early adopters. Fields and behavior may change between minor releases, including in ways that break existing manifests. In return, we promise:

- **Announced, never silent.** Every breaking change is listed under a "Breaking changes" heading in the release notes, with the old and new shape and the steps to migrate.
- **One release of notice where possible.** A field is first marked deprecated (in the docs, the CRD description and a warning Event on objects that use it) for at least one minor release before it is removed or changes meaning. Security fixes may skip the notice when keeping the old behavior would leave users exposed.
- **No silent widening of trust.** A change never makes an existing manifest less safe without an explicit opt-in: for example, it never turns off the sandbox requirement, admits more namespaces to a login, or passes through more environment variables.
- **Only one version served.** While in alpha, the CRDs serve only `v1alpha1`, with no conversion webhook. Upgrading across a breaking change may mean editing manifests or recreating objects; the release notes say which.
- **Status is not a contract yet.** Status fields and condition reasons may be added or renamed. Tools should tolerate unknown fields and reasons.

## Criteria for v1beta1

`v1beta1` is cut when all of these hold:

1. The API has run in production on at least one real cluster with a sandbox runtime for at least two minor releases without a breaking change.
2. Routing and fallback (v0.2) have shipped, so the shape of `AgentRoute` and of attempts in status is proven.
3. No open issues propose changing the shape of a `v1alpha1` field.
4. Upgrading from the last `v1alpha1` release is tested end to end in CI, including conversion if the shape changed.
5. kube-api-linter passes with no exceptions, and every field has a description and validation.

From `v1beta1` on, breaking changes need a new API version, and the previous version stays served for at least two minor releases with a conversion path.

## What is not covered

- Helm chart values follow the chart's own version and changelog; breaking value changes are called out in its release notes.
- The entrypoint's internal formats (termination message layout, artifact file names beyond those documented in the [API reference](api.md)) may change without notice.
