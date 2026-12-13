# Security policy

## Reporting a vulnerability

Report vulnerabilities privately through GitHub: [report a vulnerability](https://github.com/shawnazar/switchyard/security/advisories/new). Do not open a public issue, discussion or pull request for a security problem.

Include what you found, how to reproduce it, and the impact you expect. We aim to send a first response within 14 days, then agree on a fix and disclosure timeline with you. We credit reporters in the advisory unless you ask us not to.

## Supported versions

None yet. switchyard is pre-alpha and has no releases. Once releases exist, the latest minor release will receive security fixes.

## Scope

Of particular interest, given the design:

- Any path by which the controller can read Secret data.
- Escapes from job pod hardening (Pod Security, sandbox runtime, NetworkPolicy).
- Ways to make a run fall back onto a login owned by a different person.
- Ways for a tenant to create or modify AgentAccounts or AgentRoutes.

Vulnerabilities in the AI CLIs themselves should go to their vendors.

## How we handle reports

- Reports go through GitHub private vulnerability reporting. The fix is developed in a private security advisory and its temporary private fork, never in a public branch.
- Maintainers use two-factor authentication on their GitHub accounts.
- CI scans every pull request and runs on a schedule: CodeQL (security-extended queries) for Go, `govulncheck` for known vulnerabilities in reachable code (`make vulncheck`), dependency review, gitleaks and zizmor for workflows.
- Releases are built and signed by CI without stored signing keys (keyless signing and GitHub attestations), so there is no long-lived key to steal.

## If a secret leaks

Applies to any credential committed to this repository or pasted into an issue, pull request, discussion or log: a token, API key, kubeconfig, cloud key or CLI login.

1. **Revoke and rotate first.** Treat the secret as compromised the moment it is public. Revoke it at its provider and issue a new one before doing anything else. Deleting a commit or comment does not un-leak it: forks, caches and clones may already hold it.
2. **Check for misuse.** Review the provider's audit or usage logs for the exposure window.
3. **Remove it from view.** Edit or delete the comment, or rewrite the branch if it has not merged. For merged history, contact GitHub Support to purge cached views and pull request refs.
4. **Tell affected users.** If users or their data could be affected, publish a security advisory explaining what leaked, for how long, and what to do.
5. **Prevent a repeat.** Add a test, a gitleaks rule or a `.gitignore` entry that would have caught it.

Contributors: if you notice a secret in this repository or its issues, report it privately as above rather than in public.
