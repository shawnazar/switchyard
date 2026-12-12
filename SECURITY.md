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
- Ways for a tenant to create or modify CLILogins or CLIRoutes.

Vulnerabilities in the AI CLIs themselves should go to their vendors.
