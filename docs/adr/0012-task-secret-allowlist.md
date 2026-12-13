# ADR 0012: Secrets a task may reference are listed on its Namespace

- Status: Accepted
- Date: 2026-12-12

## Context

An AgentTask names Secrets that its job pod reads: `spec.promptFrom.secretKeyRef`, `spec.workspace.credentials` and `spec.output.s3.credentials`. The controller passes these references into the Job without reading the Secrets ([ADR 0003](0003-controller-never-reads-secrets.md)), and the kubelet resolves them. So anyone allowed to create AgentTasks can use a task to reach any Secret in that namespace. For example, a task can point its S3 credentials at a service's token and upload to an endpoint the author controls, or read a Secret as the prompt. The agenttask editor role grants only AgentTasks, so this would be an escalation to Secret access. A review found it before the first release.

## Decision

- A ValidatingAdmissionPolicy, `task-secrets`, refuses an AgentTask on create or update when it references a Secret that is not listed in the annotation `switchyard.shawnazar.me/allowed-secrets` on its Namespace (comma-separated names). With no annotation, a task may reference no Secret. Tasks that reference none are unaffected.
- The list is on the Namespace, read through the policy's `namespaceObject`. Changing it takes update rights on the Namespace, which tenants do not usually have, and a list missing means deny.
- The login Secret is not affected: it comes from the AgentAccount, which tenants cannot create, and the account's `allowedNamespaces` already controls where it is used.

## Alternatives

- **A per-namespace ConfigMap as the policy's param.** The API server resolves params before it evaluates match conditions, so a missing ConfigMap would refuse every task, or, with `parameterNotFoundAction: Allow`, skip the check entirely. Writing the ConfigMap would also be open to anyone with `edit` in the namespace.
- **A label on each allowed Secret.** Admission cannot look up the Secret, and the controller must not read it.
- **Check in the controller.** The controller would still not know a Secret's purpose without reading it. Admission refuses the task before any Job exists.

## Consequences

- Each tenant namespace that uses Secret references needs the annotation, set by whoever manages Namespaces. The quickstart sets it.
- Without the chart's admission policies, nothing enforces the list. `admissionPolicies.enabled` stays the default.
- Someone who can already read Secrets in the namespace gains nothing from this; the check protects Secrets from users who can only create AgentTasks.
