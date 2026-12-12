# ADR 0006: Jobs run in the CLIRun's namespace, next to a login Secret placed by a secret manager

> Kind names in this record predate [ADR 0010](0010-kind-names.md): CLIRun is now AgentTask, CLILogin is AgentAccount, CLIRoute is AgentRoute.

- Status: Accepted
- Date: 2026-12-11

## Context

A Job pod receives its login through `env` with `secretKeyRef` ([ADR 0003](0003-controller-never-reads-secrets.md)). Kubernetes resolves `secretKeyRef` only in the pod's own namespace. The draft design kept `CLILogin` objects and their Secrets in the operator namespace and left open where Jobs run.

Running Jobs in the operator namespace does not work well:

- Every other reference in a run is also namespace-local: S3 credentials (`output.s3.credentials`) and `promptFrom`. They would have to live in the operator namespace too, so tenants would need write access there.
- Tenants and their policy engines cannot govern pods outside their own namespace. A common setup enforces pod rules (sandbox runtime, image registry, signatures) and egress limits per namespace with Kyverno or Gatekeeper and NetworkPolicy. Those rules would not apply.
- Jobs from every tenant would share one namespace, which mixes their pods, events and quotas.

Copying the Secret into the tenant namespace from the controller is ruled out by ADR 0003.

## Decision

1. **Jobs run in the CLIRun's namespace.** The controller creates the Job, and every namespace-local reference in it resolves there.
2. **The login Secret lives in that namespace too, placed by a secret manager.** The recommended source is an external secret manager through its Kubernetes operator: External Secrets Operator, the Infisical operator, or Sealed Secrets for Git-only setups. switchyard never creates, copies or reads the Secret. Hand-made Secrets work but the docs treat them as a development shortcut.
3. **`CLILogin` stays in the operator namespace.** Tenants cannot write it, so they cannot change its owner, its cooldown or its status. Its spec gains:
   - `secretRef: {name, key}`, resolved in the namespace of the run that uses the login (not in the operator namespace).
   - `allowedNamespaces`: a namespace label selector. A run, routed or pinned, may use the login only from a matching namespace. Otherwise the run gets `Admitted=False`, reason `LoginNotAllowed`.
   - Optional `allowedImages`: registry prefixes or digests the login may be injected into. Since the image receives the token, this limits which code can see it.
4. **A namespace that holds a login belongs to that login's owner.** Anyone who can read Secrets or create pods in the namespace can reach the token, so the docs say: put a person's logins only in namespaces that person (or their automation) controls, grant nobody `get` on Secrets there, and limit pod creation to the controller and that person's tools.
5. **The controller still has no Secret permissions.** It gets `create`, `delete`, `get`, `list` and `watch` on Jobs and `get`, `list` and `watch` on Pods in tenant namespaces. The chart binds a ClusterRole per namespace with RoleBindings (a `tenantNamespaces` value), or cluster-wide when the operator chooses.
6. **A missing Secret is detected from the pod, not the Secret.** When the kubelet cannot resolve the `secretKeyRef`, the pod reports `CreateContainerConfigError`. The controller fails the attempt with reason `LoginSecretMissing` and an Event. This does not trigger a cooldown or a fallback onto another candidate. The `CLILogin` `Ready` condition reflects recent attempt outcomes, not Secret existence.

## Alternatives considered

- **Jobs in the operator namespace.** Rejected for the reasons in Context.
- **Controller copies the Secret.** Violates ADR 0003.
- **Secrets Store CSI driver.** Needs a volume, and the hardened pod shape allows no Secret or credential volumes.
- **Pod fetches the login at start with a workload identity.** Needs a ServiceAccount token in the pod, which the hardened pod shape forbids, and adds a network dependency on the secret store.
- **`CLILogin` in the tenant namespace.** Tenants could edit status and cooldowns, and owner checks would rest on objects the tenant controls.

## Consequences

- Per-namespace pod policy, egress rules and quotas apply to switchyard Jobs with no extra work.
- A login used from several namespaces needs one Secret copy per namespace, each placed by the secret manager. The docs recommend one namespace per person.
- Onboarding a tenant namespace is a cluster-admin step: label it to match the `CLILogin`'s `allowedNamespaces`, and have the secret manager place the login Secret there.
- Pinned mode checks `allowedNamespaces` like routed mode, so naming another person's `CLILogin` in `loginRef` fails admission.
- The controller's Job and Pod permissions reach tenant namespaces. It still cannot read credentials.
- `docs/design.md`, `docs/api.md` and `docs/integrations.md` change in the same PR: the Secret placement open question closes, the `CLILogin` example gains `allowedNamespaces`, and the `Ready` reason `SecretPresent` is replaced.
