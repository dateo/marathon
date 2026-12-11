---
type: Reference
title: "Conventions"
description: "The rules the stack's code and docs follow: dependencies and registries, security boundaries, A2UI usage, UI design and accessibility, compatibility with running agents, and the documentation format."
tags: [developer, conventions, security, design, docs]
status: stable
generated: {by: claude-code/opus-5-5, at: "2026-12-11T18:05:00Z"}
---

# Conventions

# How are dependencies chosen and pinned?

- Pin exact versions (`react@19.3.1`, not `^19`), in `package.json`, `go.mod` and Dockerfile
  `ARG`s, and choose releases that are at least two weeks old.
- Verify downloaded binaries against the published checksums, as the agent Dockerfile does for
  helm and golangci-lint.
- Docker Hub images are pulled through `DOCKER_REGISTRY` (`docker.io`); images from
  ghcr.io, mcr.microsoft.com and gcr.io come from those registries.
- A service image that is pulled, not built, is pinned as `tag@sha256:<digest>`, the digest
  of the multi-arch index (the registry's `Docker-Content-Digest` for the tag), never `:latest`.
  An image that publishes only `latest` is pinned by digest alone, with the date in a comment.
- `npm install -g` names an exact version for every package; a source cloned with git is
  checked out at a full commit hash and checked with `git rev-parse HEAD`.
  `tests/test_stack.py` (`SupplyChainTests`) fails on `:latest` images in the compose files and
  on unpinned global npm installs in the Dockerfiles. `CLAUDE_CODE_VERSION=latest` is the one
  exception: `make build` resolves it to the current version first.

# Which security rules must every change keep?

- No container gets the Docker socket. Docker work goes through the host worker and its fixed
  list of operations.
- Only the broker's UI listener is published, loopback by default. New endpoints go behind the
  access list and `authUI` (or `bearerOnly` for host worker endpoints).
- Browser-facing writes need JSON and a same-origin `Origin`. Keep the strict Content Security
  Policy: no inline scripts or styles; only `/terminal.html` may use inline styles (xterm.js), and only the web UI frames it.
- Secrets never go into logs, test fixtures or chat transcripts. Tests use test tokens such as
  `hooktest` and `uitest-0123456789abcdef`.
- The relay types into a tmux pane only after checking that the item's Claude process still owns
  it.

# How do we stay compatible with running agents?

Agent changes need a rebuild that ends tmux sessions, so the broker must keep working with
older relays and hooks. New delivery kinds are announced in the relay's `features` and only used
when announced. New fields in reports and payloads are optional on both sides.

# How is A2UI used?

- A2UI v1.0, Basic Catalog components only: Card, Column, Row, Text, TextField, ChoicePicker,
  Button. Bindings are `{"@path": "/…"}`.
- Action names are qualified by the item kind (`idle.reply`), and the broker checks the kind.
- Every surface variant has a sample in `broker/a2ui_test.go`, validated against the vendored
  schemas.

# Which UI rules apply?

- Both UIs follow the dateo Design System, see [UI design](ui-design.md): its tokens, wording
  and components. The mark and its rules are in [UI design](ui-design.md#brand); use the files in
  `docs/images/brand/`, never redraw or retype them.
- Phone first: inputs use 16-pixel text on touch screens (no zoom), touch targets at least 40 to
  44 pixels, no sideways page scroll; wide content such as tables scrolls inside its box.
- Code is shown with `components/code.jsx`: highlight.js with a registered set of languages,
  colours from the dateo tokens in `index.css` (classes only, so the CSP holds), and a Copy
  button that falls back to `execCommand` where the page is not a secure context (plain HTTP
  on a VPN address).
- Plain words in the interface: say what happens and what to do next, in full sentences.

# How are the docs written?

- English, plain words, question-shaped headings with the answer first; every section stands
  on its own.
- The `docs/` folder is an [OKF 0.2](https://github.com/GoogleCloudPlatform/knowledge-catalog/blob/main/okf/SPEC.md)
  bundle. Every page has YAML frontmatter with `type`, `title`, a one-line `description`,
  `tags`, `status` (`draft`, `stable` or `deprecated`) and `generated: {by, at}`: who wrote it
  (`claude-code/<model>`, `human:<id>`) and when its content last changed, in UTC. There is no
  `timestamp` key (OKF 0.1).
- Code-derived pages list their evidence as `sources`, one mapping per source:
  `{id: compose, resource: ../../compose.yaml, title: "..."}`. The resource is a path relative
  to the page, or a URL. The text cites each source with a footnote `[^compose]` after the claim
  it backs, and the page ends with one definition per source
  (`` [^compose]: `compose.yaml`: what in it backs the text ``). There is no `# Citations` list.
- `index.md` files list every page and subfolder of their folder as
  `* [Title](file) - description`, repeating the page's own description; only the root one has
  frontmatter (`okf_version: "0.2"`). `log.md` records changes under `## YYYY-MM-DD` headings,
  newest first.
- Design specs and implementation plans are working notes: they go to `notes/`, not `docs/`.
- `tests/test_docs.py` checks all of this, and that links and `#anchors` resolve.
- Diagrams are Mermaid code blocks.
- `README.md` stays plain Markdown without frontmatter and links into `docs/`.
