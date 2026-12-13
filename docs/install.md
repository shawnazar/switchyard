# Install

switchyard installs with its Helm chart, `charts/switchyard`. Every value is listed in the [chart README](https://github.com/shawnazar/switchyard/blob/main/charts/switchyard/README.md). Kubernetes 1.30 or later is required, for ValidatingAdmissionPolicy.

```sh
helm install switchyard oci://ghcr.io/shawnazar/charts/switchyard \
  --namespace switchyard-system --create-namespace
```

The chart is published with the first release. Until then, install from a clone with `helm install switchyard charts/switchyard` and set `jobImages.clone.digest` and `jobImages.uploader.digest` to images you built: Job images are always pinned by digest.

## What it creates

| Object | Scope | Purpose |
|---|---|---|
| CRDs `AgentTask`, `AgentAccount` | cluster | Kept on uninstall (`crds.keep`), so removing the chart never deletes tasks or accounts. A kept CRD still belongs to the old release: reinstall with the same release name and namespace, or set `crds.enabled=false`. |
| Deployment, ServiceAccount, metrics Service | release namespace | The controller. Restricted pod security, read-only root filesystem, no capabilities. |
| ValidatingAdmissionPolicies | cluster | See [Admission](design.md#admission). Turn off with `admissionPolicies.enabled=false`. |
| Role and RoleBinding | release namespace | AgentAccounts, slot Leases, leader election and events. |
| ClusterRole `-namespaces` | cluster | Read namespace labels, for each account's `allowedNamespaces`. |
| ClusterRole `-tasks` | cluster or per namespace | Tasks, their Jobs and pods, and events. See below. |
| ClusterRoles `-agenttask-editor`, `-agenttask-viewer` | aggregated | Users with the built-in `edit` or `admin` role can create and release tasks; `view` can read them. Turn off with `rbac.aggregateToDefaultRoles=false`. |
| ClusterRole `-agentaccount-reader` | not bound | Bind it in the release namespace for a scheduler or dashboard that reads account state. |
| ClusterRoles `-metrics-auth`, `-metrics-reader` | cluster | Token checks for the metrics endpoint, and a role to bind to Prometheus. |

The controller has no Secret verbs anywhere ([ADR 0003](adr/0003-controller-never-reads-secrets.md)). Login Secrets reach the namespaces an account allows through your secret manager, such as External Secrets, the Infisical operator or Sealed Secrets.

## Tenant namespaces

By default `-tasks` is bound with a ClusterRoleBinding: the controller can create Jobs in any namespace, and an account's `allowedNamespaces` decides which namespaces may use it.

Set `tenantNamespaces` to a list to bind `-tasks` with a RoleBinding in each listed namespace instead. The controller then watches tasks, Jobs and pods only there (`--watch-namespaces`), and has no Job or pod access anywhere else. Tasks in other namespaces are ignored. Add a namespace by upgrading the release.

## Sandbox

Tasks are refused unless they run under a sandbox RuntimeClass, `gvisor` by default (`sandbox.runtimeClassName`). Allow more with `sandbox.allowedRuntimeClasses`. On a cluster without a sandbox runtime, such as kind, set `sandbox.required=false` and `sandbox.runtimeClassName=""`: tasks then run with a plain runtime and carry an `Unsandboxed` condition ([ADR 0005](adr/0005-sandbox-required-by-default.md)).
