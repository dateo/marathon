---
type: Reference
title: "OpenSSF Baseline Level 1"
description: "How marathon meets each control of the OpenSSF Open Source Project Security Baseline at Level 1, with the evidence and the GitHub settings it depends on."
tags: [security, openssf, baseline, governance, ci]
aliases: [osps baseline, security baseline]
status: stable
generated: {by: claude-code/opus-5-5, at: "2026-12-04T08:00:00Z"}
sources:
  - {id: baseline, resource: "https://baseline.openssf.org/versions/2026-08-28.html", title: "OpenSSF OSPS Baseline, version 2026.08.28"}
  - {id: ci, resource: ../../.github/workflows/ci.yml, title: "CI checks: attribution, secrets, build output, builds and tests"}
  - {id: ruleset, resource: ../../.github/rulesets/main.json, title: "The protection of main"}
  - {id: pre-commit, resource: ../../scripts/hooks/pre-commit, title: "Refuses attribution, environment files and key-like lines"}
  - {id: github-settings, resource: ../../scripts/github-settings.sh, title: "Applies the GitHub settings and prints the organisation's"}
  - {id: gitleaks, resource: ../../.gitleaks.toml, title: "The secret scan's settings and allowed test values"}
  - {id: security-insights, resource: ../../security-insights.yml, title: "The project's security facts in machine-readable form"}
  - {id: about, resource: ../../.github/about.json, title: "The repository's description, homepage and topics"}
  - {id: test-requirements, resource: ../../tests/requirements.txt, title: "The pinned Python packages of the tests"}
  - {id: security, resource: ../../SECURITY.md, title: "How to report a vulnerability"}
  - {id: contributing, resource: ../../CONTRIBUTING.md, title: "How to report a bug and make a change"}
---

# OpenSSF Baseline Level 1

marathon is prepared for Level 1 of the [OpenSSF Open Source Project Security Baseline](https://baseline.openssf.org/)
(OSPS Baseline), version [2026.08.28](https://baseline.openssf.org/versions/2026-08-28.html). Level 1
is the minimum for any open source project: who may change what, how CI treats untrusted input,
no secrets or build output in Git, documentation, licence and a security contact.[^baseline]

[`security-insights.yml`](../../security-insights.yml) (Security Insights 2.2) states the same
facts in machine-readable form for Baseline tooling such as the OSPS Baseline scanner: the
repositories, the security policy and contact, the user guides, the licence and the tools.[^security-insights]

Most controls are met by files in the repository. Some depend on GitHub settings: those are
written down as code (`.github/rulesets/main.json`) and applied by `scripts/github-settings.sh`
(see "Which settings does GitHub need?" below).

> **Note (2026-12-03):** a check of the live repository through the GitHub API found that the
> GitHub settings are not applied yet: there is no ruleset (OSPS-AC-03.01, OSPS-AC-03.02),
> private vulnerability reporting is off, and secret scanning and push protection are off. An
> admin still has to run `scripts/github-settings.sh` and upload the social preview. Until then
> OSPS-AC-03.01 and OSPS-AC-03.02 are not met, and no Baseline scanner run is recorded below.
> OSPS-VM-02.01 is met: SECURITY.md names the e-mail address <info+security@dateo.io> for when
> GitHub's **Report a vulnerability** is not offered. OSPS-BR-07.01 rests on the pre-commit
> hook and the gitleaks scan in CI until secret scanning is on. The same check confirmed the
> organisation settings: two-factor authentication is required and the default repository
> permission is "read" (OSPS-AC-01.01, OSPS-AC-02.01).

# How is each control met?

| Control | What it asks | How marathon meets it |
|---|---|---|
| OSPS-AC-01.01 | Multi-factor authentication for sensitive actions in the repository | The dateo organisation requires two-factor authentication for its members (organisation setting, confirmed by an owner on 2026-11-28 and read through the GitHub API on 2026-12-03: `two_factor_requirement_enabled` is true; `scripts/github-settings.sh` prints it). |
| OSPS-AC-02.01 | New collaborators get the lowest privileges by default | The organisation's default repository permission is "read" or "none" (confirmed by an owner on 2026-11-28 and read through the GitHub API on 2026-12-03: `default_repository_permission` is `read`; the script prints it); maintainers grant more by hand. |
| OSPS-AC-03.01 | No direct commits to the primary branch | Ruleset `main`: changes only through pull requests, CI check `test` must pass.[^ruleset] |
| OSPS-AC-03.02 | Deleting the primary branch needs explicit intent | Ruleset `main` blocks deletion and force pushes. |
| OSPS-BR-01.01 | CI sanitises untrusted metadata | `ci.yml` passes the base branch name only through an environment variable, checks it against a safe pattern, and never interpolates PR titles, branch names or commit messages into scripts.[^ci] |
| OSPS-BR-01.03 | Untrusted code never reaches privileged credentials | Pull requests run on `pull_request` (never `pull_request_target`) with a read-only token, `persist-credentials: false` and no secrets. |
| OSPS-BR-03.01 | Project URLs only over encrypted channels | The repository, issues, docs and every link in them use HTTPS (or SSH for Git). Plain `http://` appears only for loopback and the stack's internal network. |
| OSPS-BR-03.02 | Distribution channels authenticated | marathon is distributed as source from GitHub over HTTPS or SSH; images are built locally from that source. No other download channel exists. |
| OSPS-BR-07.01 | No unencrypted secrets in Git | `.env` and per-install files are ignored; the pre-commit hook (`make hooks`) refuses environment files and lines that look like keys or tokens;[^pre-commit] CI scans the whole history with gitleaks (pinned, checksum verified; `.gitleaks.toml` allows only two documented test values: the test broker token `uitest-0123456789abcdef` and the client secret of the throwaway Keycloak in `scripts/keycloak/`).[^gitleaks] The control rests on these two today; GitHub secret scanning with push protection is off until an admin runs `scripts/github-settings.sh`. |
| OSPS-DO-01.01 | User guides for the basic functionality | [How-to guides](../how-to/): setup, stackctl, the web UI on the phone, the inbox, MCP servers, agents and accounts, updates, the host worker, troubleshooting; destructive steps carry warnings (for example `docker compose down -v`). |
| OSPS-DO-02.01 | A guide for reporting defects | [CONTRIBUTING.md](../../CONTRIBUTING.md) "Reporting a bug" and the bug report form in `.github/ISSUE_TEMPLATE/`.[^contributing] |
| OSPS-GV-02.01 | Public discussion of changes and usage problems | [GitHub issues](https://github.com/dateo/marathon/issues), named in CONTRIBUTING.md. |
| OSPS-GV-03.01 | The contribution process is documented | [CONTRIBUTING.md](../../CONTRIBUTING.md) "Making a change". |
| OSPS-LE-02.01 | Source licence meets the OSI or FSF definition | Apache-2.0, approved by both. |
| OSPS-LE-02.02 | Released assets under such a licence | Releases are tags of this repository: the same source under the same licence. |
| OSPS-LE-03.01 | Licence in the repository's LICENSE file | [LICENSE](../../LICENSE) at the repository root. |
| OSPS-LE-03.02 | Licence included with released assets | Every tag and source archive contains LICENSE at its root. |
| OSPS-QA-01.01 | Repository publicly readable at a static URL | https://github.com/dateo/marathon. |
| OSPS-QA-01.02 | Public record of all changes, who made them and when | The Git history; the ruleset forbids force pushes, so `main` is never rewritten. |
| OSPS-QA-02.01 | List of direct dependencies | `broker/go.mod`, `tui/go.mod`, `broker/webui/package.json` (with `package-lock.json`); the images pin their tools in the Dockerfiles; `tests/requirements.txt` for the Python tests;[^test-requirements] the relay and scripts use the Python standard library only. |
| OSPS-QA-04.01 | List of the project's codebases | README "Codebases" and `security-insights.yml`: this repository and [phei](https://github.com/dateo/phei), optional. |
| OSPS-QA-05.01 | No generated executable artifacts in Git | The web UI build (`broker/web/`) is ignored and built by `make web` and by the broker image; CI fails if it is committed. |
| OSPS-QA-05.02 | No unreviewable binary artifacts in Git | No compiled binaries or libraries; CI rejects executables. The only binary files are images (`docs/images/`, the logo) and the IBM Plex fonts (SIL OFL 1.1), which the control does not cover. |
| OSPS-VM-02.01 | Security contacts in the documentation | [SECURITY.md](../../SECURITY.md): private reports through GitHub's "Report a vulnerability" (works once private vulnerability reporting is on), or by e-mail to <info+security@dateo.io>.[^security] |

# Which settings does GitHub need?

Run `GITHUB_TOKEN=… scripts/github-settings.sh` with a token that may administer the repository,
right after the repository is made public (rulesets on private repositories, private vulnerability
reporting and secret scanning need a paid plan otherwise). It:[^github-settings]

1. sets the description, homepage and topics from `.github/about.json`,[^about] makes sure issues are on,
   and turns on "Automatically delete head branches", so a pull request's branch is deleted when
   it is merged (it can be restored from the pull request);
2. creates or updates the ruleset `main` from `.github/rulesets/main.json` (pull requests only,
   CI check `test` required, no deletion, no force push);
3. turns on private vulnerability reporting, which SECURITY.md points to;
4. turns on secret scanning with push protection;
5. prints the organisation's two-factor requirement and default repository permission, which an
   organisation owner sets under the organisation's settings (Authentication security; Member
   privileges).

The ruleset requires no approving review, so a single maintainer can merge after CI passes; raise
`required_approving_review_count` when the project has more maintainers.

# What will the Baseline scanner report?

The OSPS Baseline scanner (`pvtr` with its GitHub repository plugin, catalog `osps-baseline`,
applicability `maturity-1`) reads the repository, its settings and `security-insights.yml`. Run
it after publication with a token of an organisation owner and record the result here.

One result is expected to differ from this page: the scanner counts a ruleset as protecting the
default branch (OSPS-AC-03.01) only when it restricts updates or requires at least one approving
review. The ruleset `main` requires a pull request without an approval, because a single
maintainer cannot approve their own pull request. Every direct push is still refused, which is
what the control asks; making the scanner pass would need a bypass that weakens the protection.
Once there is a second maintainer, set `required_approving_review_count` to 1 and the result
passes.

# What do we do on the day we publish?

1. Check that the last CI run on `main` passed.
2. Settings › General › Danger zone › Change visibility › Public.
3. Run `GITHUB_TOKEN=… scripts/github-settings.sh` and read its output: every step says "done",
   "created", "updated" or "enabled", and the organisation shows two-factor authentication
   required and a default permission of read or none.
4. Settings › General › Social preview: upload `docs/images/brand/marathon-social-preview.png`
   (1280 × 640; GitHub has no API for it).
5. Run the Baseline scanner and record its result above.
6. Open the repository page signed out: the README shows the logo, the CI badge is green,
   **Security › Report a vulnerability** is offered and **Issues › New issue** offers the bug
   report form.
7. Try a direct push to `main`: GitHub refuses it.

# What keeps it true?

- CI runs on every pull request: the secret scan, the check for build output and executables, and
  the commit message check fail the build.
- New dependencies are pinned and listed in the files above ([conventions](conventions.md)).
- When the Baseline publishes a new version, compare this table with its Level 1 list and update
  the version link at the top.

[^baseline]: `https://baseline.openssf.org/versions/2026-08-28.html`: the OpenSSF Open Source Project Security Baseline, version 2026.08.28, and its Level 1 controls.
[^ci]: `.github/workflows/ci.yml`: the checks on every push and pull request: attribution, secrets, build output, builds and tests.
[^ruleset]: `.github/rulesets/main.json`: the protection of `main`.
[^pre-commit]: `scripts/hooks/pre-commit`: rejects staged changes that add tooling attribution, environment files or lines that look like keys or tokens.
[^github-settings]: `scripts/github-settings.sh`: applies the repository's description, the ruleset, private vulnerability reporting and secret scanning, and prints the organisation settings.
[^gitleaks]: `.gitleaks.toml`: the secret scan's settings and the two allowed test values.
[^security-insights]: `security-insights.yml`: the project's security facts in machine-readable form.
[^about]: `.github/about.json`: the repository's description and topics.
[^test-requirements]: `tests/requirements.txt`: the pinned Python packages of the tests.
[^security]: `SECURITY.md`: how to report a vulnerability, and the supported versions.
[^contributing]: `CONTRIBUTING.md`: how to contribute, and the rules for commits.
