# switchyard

![Version: 0.1.0](https://img.shields.io/badge/Version-0.1.0-informational?style=flat-square) ![Type: application](https://img.shields.io/badge/Type-application-informational?style=flat-square) ![AppVersion: 0.1.0](https://img.shields.io/badge/AppVersion-0.1.0-informational?style=flat-square)

Runs official AI coding CLIs as hardened Kubernetes Jobs on your own logins.

## Install

```sh
helm install switchyard oci://ghcr.io/shawnazar/charts/switchyard \
  --namespace switchyard-system --create-namespace \
  --set jobImages.clone.digest=sha256:REPLACE_ME \
  --set jobImages.uploader.digest=sha256:REPLACE_ME
```

Release builds set both Job image digests, so they are only needed for a build from source.

- **Sandbox.** Tasks are refused unless they run under a sandbox RuntimeClass (`gvisor` by default). On a cluster without one, such as kind, set `sandbox.required=false` and `sandbox.runtimeClassName=""`; tasks then carry an `Unsandboxed` condition.
- **Secrets.** The controller has no Secret verbs. Place each login Secret in the namespaces its AgentAccount allows with a secret manager (External Secrets, the Infisical operator or Sealed Secrets).
- **Tenant namespaces.** By default the controller can create Jobs in every namespace. Set `tenantNamespaces` to grant that only in a list of namespaces; the controller then watches only those.
- **CRDs.** Installed from the chart and kept on uninstall (`crds.keep`), so uninstalling never deletes tasks or accounts. Remove them by hand when you mean to.

## Requirements

Kubernetes: `>=1.30.0-0`

## Values

| Key | Type | Default | Description |
|-----|------|---------|-------------|
| admissionPolicies.enabled | bool | `true` | Install the ValidatingAdmissionPolicies (account labels and namespace, Job credentials). |
| affinity | object | `{}` | Affinity. |
| crds.enabled | bool | `true` | Install the CRDs with the chart. |
| crds.keep | bool | `true` | Keep the CRDs, and with them every AgentTask and AgentAccount, when the chart is uninstalled. |
| defaultCooldown | string | `"1h"` | How long an account cools down after a usage limit with no reported reset time. |
| image.digest | string | `""` | Controller image digest (`sha256:...`). Preferred over a tag. |
| image.pullPolicy | string | `"IfNotPresent"` | Image pull policy. |
| image.repository | string | `"ghcr.io/shawnazar/switchyard"` | Controller image repository. |
| image.tag | string | `""` | Controller image tag. Defaults to the chart appVersion. Ignored when `digest` is set. |
| imagePullSecrets | list | `[]` | Pull secrets for the controller pod. |
| jobImages.clone.digest | string | `""` | Clone image digest (`sha256:...`). Required. |
| jobImages.clone.repository | string | `"ghcr.io/shawnazar/switchyard-clone"` | Clone init container image repository. |
| jobImages.uploader.digest | string | `""` | Uploader image digest (`sha256:...`). Required. |
| jobImages.uploader.repository | string | `"ghcr.io/shawnazar/switchyard-uploader"` | Uploader sidecar image repository. |
| jobProxy.httpsProxy | string | `""` | HTTP CONNECT proxy for job pods, such as http://egress-proxy.egress:3128. Set as HTTPS_PROXY and HTTP_PROXY on the clone, cli and uploader containers. TLS stays end to end; the proxy must allow the CLI vendor's API, the git host and the S3 endpoint. |
| jobProxy.noProxy | string | `""` | Comma-separated hosts reached without the proxy, set as NO_PROXY. |
| leaderElection.enabled | bool | `true` | Use leader election, so a second replica can take over. |
| logLevel | string | `"info"` | Log level: debug, info or error. |
| metrics.enabled | bool | `true` | Serve metrics on :8443 behind Kubernetes authentication and authorization. |
| metrics.serviceMonitor.enabled | bool | `false` | Create a Prometheus Operator ServiceMonitor. |
| metrics.serviceMonitor.interval | string | `"30s"` | Scrape interval. |
| metrics.serviceMonitor.labels | object | `{}` | Extra labels, for example the label your Prometheus selects on. |
| nodeSelector | object | `{}` | Node selector. |
| podAnnotations | object | `{}` | Extra pod annotations. |
| podLabels | object | `{}` | Extra pod labels. |
| rbac.aggregateToDefaultRoles | bool | `true` | Aggregate AgentTask roles into the built-in edit, admin and view ClusterRoles, so namespace users can create, release and read tasks. |
| replicaCount | int | `1` | Controller replicas. Leader election keeps one active. |
| resources | object | `{"limits":{"cpu":"500m","memory":"256Mi"},"requests":{"cpu":"10m","memory":"64Mi"}}` | Controller resources. |
| sandbox.allowedRuntimeClasses | list | `[]` | Other RuntimeClasses tasks may request. |
| sandbox.required | bool | `true` | Refuse tasks that would run without a sandbox RuntimeClass. Set false only on clusters without one, such as kind; tasks then carry an Unsandboxed condition. |
| sandbox.runtimeClassName | string | `"gvisor"` | RuntimeClass for tasks that name none. Empty for none. |
| serviceAccount.annotations | object | `{}` | Annotations for the controller ServiceAccount. |
| tenantNamespaces | list | `[]` | Namespaces whose AgentTasks the controller runs. Empty means every namespace, with a ClusterRoleBinding for Jobs and pods. When set, the controller watches only these namespaces and gets a RoleBinding in each, so it has no Job or pod access anywhere else. |
| tolerations | list | `[]` | Tolerations. |
