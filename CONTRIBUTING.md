# Contributing to marathon

Thanks for helping. This page says where to ask, how to report a bug and how a change gets into
marathon.

## Where to ask and discuss

Questions, ideas and problems with using marathon go into
[GitHub issues](https://github.com/dateo/marathon/issues). Everything there is public, including
the discussion of proposed changes before anyone writes code. For a larger change, open an issue
first so we can agree on the approach.

Security problems are the exception: report them privately, as [SECURITY.md](SECURITY.md) says.

## Reporting a bug

Open an issue with the **Bug report** form. It asks for:

- what you did, what you expected and what happened instead;
- the commit you run (`git rev-parse --short HEAD`) and the Claude Code version
  (`docker compose exec claude-1 claude --version`);
- where it happened: web UI (browser and device), stackctl, an agent, or the stack itself;
- logs if they help (`make logs`, or `docker compose logs session-broker`). Remove tokens, host
  names and anything private before you paste them.

We read new issues, label them, ask for what is missing and say whether we plan a fix. Fixes land
on `main`; the issue is closed with a link to the change.

## Making a change

1. Fork the repository and create a branch from `main`.
2. Install the commit hooks once: `make hooks`. They reject tooling attribution in commit
   messages and added lines, environment files, and lines that look like keys or tokens.
3. Make the change. Follow the [conventions](docs/developer/conventions.md) and, for the
   interface, [UI design](docs/developer/ui-design.md). The [developer guide](docs/developer/developer-guide.md)
   explains the parts and how to try a change against a [test broker](docs/developer/test-broker.md).
4. Run the tests:

   ```bash
   make test                               # session-broker, stackctl, web UI (builds it if missing)
   python3 -m unittest discover -s tests   # compose, scripts and relay
   ```

5. Update the docs in `docs/` when behaviour changes, and add a line to `docs/log.md`.
6. Open a pull request against `main`. Describe what changes for the user and how you tested it.

`main` is protected: every change arrives through a pull request, and CI must pass (tests, commit
message check, secret scan, no build output in Git) before a maintainer merges it. Commit
messages describe the change in plain words; we keep the history readable and do not rewrite
`main`.

## Dependencies

Pin every new dependency to an exact version that has been released for at least two weeks, in
`go.mod`, `package.json` or a Dockerfile `ARG`. Don't commit build output: `broker/web/` is built
by `make web` and by the broker image.

## Licence

marathon is licensed under the [GNU Affero General Public License v3.0](LICENSE) (AGPL-3.0-only).
By contributing you agree that your contribution is licensed under the same terms.
