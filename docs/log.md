# Documentation update log

## 2026-11-27

* **Creation**: Set up `docs/` as an OKF bundle with [how-to guides](how-to/), [architecture](architecture/) and a [developer guide](developer/), Mermaid diagrams and a [glossary](glossary.md).
* **Update**: Moved `design.md`, `a2ui-plan.md` and `phei-adoption.md` into [developer/](developer/) as `ui-design.md`, `a2ui-plan.md` and `phei-adoption.md`, with frontmatter.
* **Creation**: Added web UI screenshots in [images/](images/), taken with Playwright against a test broker with demo data.
* **Update**: Moved the setup, operation and architecture details out of `README.md` into the bundle, and corrected what had gone stale there: agents keep their home in `claude_N_home` and `claude_N_state` under `/home/USER_NAME`, the repositories are mounted at `~/src/gitlab.autonubil.net`, and the broker's web UI is the one published port.
