# Contributing to switchyard

Thanks for your interest. switchyard is pre-alpha: the operator skeleton exists and v0.1 is in progress. Useful contributions right now are issues labeled `good first issue`, and comments on the [design](docs/design.md), the [API sketch](docs/api.md) and the [open questions](docs/design.md#open-questions).

## Ground rules

- Follow the [Code of Conduct](CODE_OF_CONDUCT.md).
- Report security problems privately, see [SECURITY.md](SECURITY.md).
- Never paste credentials or raw CLI output into issues, pull requests or Discussions: no tokens, API keys, `auth.json` or other login files, kubeconfigs, Secret contents, or unredacted logs and CLI streams. CLI output can contain tokens, email addresses, account IDs and home directory paths. Redact them first (for example `REDACTED`). If you pasted something by mistake, delete it and rotate the credential, see [SECURITY.md](SECURITY.md#if-a-secret-leaks).
- Read [docs/terms.md](docs/terms.md). Contributions that help share or pool accounts across people, or that turn switchyard into a model proxy, will not be accepted.
- Never paste tokens, kubeconfigs or unredacted CLI output into issues, pull requests or Discussions. See [Do not paste credentials or raw output](#do-not-paste-credentials-or-raw-output).

## Do not paste credentials or raw output

Never paste tokens, kubeconfigs, auth files, Secret contents or unredacted CLI output into issues, pull requests or Discussions. This includes logs and output from commands such as `kubectl get`, `kubectl describe` and `kubectl logs`, which can contain credentials, tokens, certificates, private keys and personal data.

Redact anything sensitive before sharing and replace it with a placeholder such as `<token>` or `<redacted>`. Share only the redacted logs and output needed to reproduce the problem.

If you paste a credential by accident, treat it as compromised: revoke or rotate it as soon as possible, remove the paste if you can, and tell a maintainer privately (see [SECURITY.md](SECURITY.md)).

## Workflow

1. Open or find an issue describing the problem or idea. For questions and early ideas, use [Discussions](https://github.com/shawnazar/switchyard/discussions).
2. One issue, one branch, one pull request.
3. Update docs in the same pull request as the change.
4. A maintainer reviews. CI must pass.

## Commits

- **DCO sign-off is required** on every commit. Sign off with `git commit -s`, which adds `Signed-off-by: Your Name <you@example.com>`. By signing off you certify the [Developer Certificate of Origin](https://developercertificate.org/). You may use your GitHub noreply address.
- Use [Conventional Commits](https://www.conventionalcommits.org/): `feat:`, `fix:`, `docs:`, `chore:`, `refactor:`, `test:`, `ci:`. The pull request title follows the same format.

## Proposing design changes

Changes to the API, security model or project contract need an Architecture Decision Record:

1. Copy the format of an existing file in [docs/adr](docs/adr) to the next number.
2. Fill in Context, Decision and Consequences. Set status to Proposed.
3. Open a pull request. It stays open for at least 7 days for comment (see [GOVERNANCE.md](GOVERNANCE.md)).
4. On merge the status becomes Accepted. An ADR that replaces another marks the old one Superseded.

## Style

- Plain, concise English. No em dashes.
- Pin every version. GitHub Actions use full commit SHAs with a version comment.
- Workflows use GitHub-hosted runners only (`ubuntu-*`, `macos-*`, `windows-*`). Self-hosted runners are refused by CI because fork PRs run untrusted code.
- The API group is `switchyard.shawnazar.me`; examples use it, with placeholder names and hosts such as `example.com`.

## Development setup

Install the pre-commit hooks once. They mirror CI: em dash check, gitleaks, actionlint, YAML and JSON checks, whitespace fixes.

```sh
pip install pre-commit==4.7.0
pre-commit install
```

Docs:

```sh
python3 -m venv .venv && . .venv/bin/activate
pip install --require-hashes --no-deps -r docs/requirements.txt
mkdocs serve        # or: mkdocs build --strict
```

To change a docs dependency, edit `docs/requirements.in`, then regenerate the hashed lock file with Python 3.13: `cd docs && pip-compile --generate-hashes --strip-extras --allow-unsafe -o requirements.txt requirements.in`.

Go (the version in `go.mod`, plus `make`):

```sh
make test             # unit tests and envtest, including CRD validation tests
make lint             # golangci-lint with kube-api-linter and logcheck
make manifests generate   # regenerate CRDs, RBAC and deepcopy; commit the result
```

Tests never call a real CLI or use a real login. The fake CLI in `cmd/fakecli` stands in for one: `FAKECLI_MODE` picks `succeed`, `quota` (exit 75 with a reset time and meters), `hang` or `crash`. Build its image with `make docker-build-fakecli`. It follows the same contract as the real entrypoint, defined in `internal/runner`.

`make` downloads pinned tool versions into `./bin`. Change API types in `api/v1alpha1/`, run `make manifests generate`, and add a validation test for any new rule.
