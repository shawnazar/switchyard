# Governance

## Current model

switchyard has a single maintainer ([MAINTAINERS.md](MAINTAINERS.md)) who makes final decisions on design, scope and releases. Decisions are made in public: in issues, pull requests, Discussions and ADRs under `docs/adr/`.

## Expectations

- switchyard is a side project. Support is best effort.
- No response time is promised for issues, questions, feature requests or pull requests. Security reports are the exception: see [SECURITY.md](SECURITY.md) for the first-response target.
- Releases happen when they are ready, not on a schedule.
- Before a release is called stable, the maintainer runs it on a real cluster with a sandbox runtime. Criteria and the checklist are in [docs/releasing.md](docs/releasing.md).
- Features that only one deployment needs may be declined to keep the project small. Forks are welcome under the license.

## How decisions are made

- Day-to-day changes: pull request review by a maintainer.
- Design changes: an ADR pull request. It stays open for at least 7 days for comment before merge, unless it fixes a security problem.
- The project contract (job runner not proxy, controller never reads Secrets, personal logins, sandbox by default) changes only through an ADR that supersedes the original.

## Becoming a maintainer

Contributors who have made sustained, quality contributions (code, reviews, docs or triage) over several months can be nominated by any maintainer. With two or more maintainers, a nomination needs no objection from existing maintainers within 14 days. When the project has three or more maintainers, governance moves from a single final decision-maker to lazy consensus with majority vote as a fallback, recorded by updating this file.

## Stepping down

Maintainers who become inactive for six months may be moved to emeritus status after being asked.

## Code of Conduct

All participants follow the [Code of Conduct](CODE_OF_CONDUCT.md).
