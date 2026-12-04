---
type: Howto
title: "How do I run the host worker?"
description: "Keep the web UI's Containers page, session operations and browser terminal working without stackctl open, by running stackctl serve as a systemd user service."
tags: [howto, host-worker, systemd, stackctl]
aliases: [stackctl serve, systemd service]
status: stable
generated: {by: claude-code/opus-5-5, at: "2026-12-03T10:50:00Z"}
sources:
  - {id: makefile, resource: ../../Makefile, title: "The serve-install target"}
  - {id: service, resource: ../../scripts/stackctl-serve.service, title: "The systemd user service"}
  - {id: tui-main, resource: ../../tui/main.go, title: "stackctl serve and its log prefix"}
  - {id: containers, resource: ../../broker/containers.go, title: "Host operations that fail when no worker picks them up"}
---

# How do I run the host worker?

Run `make serve-install`, then `systemctl --user enable --now stackctl-serve`. The service runs
`stackctl serve` from the project folder and reconnects to the broker by itself.[^service]

# Why is it needed?

The broker has no Docker access. Container updates and restarts, logs, resuming and deleting
sessions, and the terminal in the browser are all done by stackctl on the host. While the
stackctl TUI is open it does this itself; the service does it when the TUI is closed. See
[The host worker](../architecture/host-worker.md).

# Steps

1. `make serve-install`: builds `bin/stackctl` and installs
   `~/.config/systemd/user/stackctl-serve.service` pointing at this folder.[^makefile]
2. `systemctl --user enable --now stackctl-serve`: starts it now and at login.
3. Optional: `loginctl enable-linger $USER` keeps it running after you log out.

To run it by hand instead: `./bin/stackctl serve` in the project folder.

# How do I check it worked?

- `systemctl --user status stackctl-serve` shows it active; `journalctl --user -u stackctl-serve`
  shows lines starting with `stackctl serve:`.[^tui-main]
- The web UI's **Containers** page shows the services' state instead of "no host worker".

# What if it does not work?

| What you see | What it means | What to do |
|---|---|---|
| Containers page: no host worker connected | Neither the service nor the TUI runs | Start the service, or open `make tui` |
| The worker logs 401 or 403 | `BROKER_TOKEN` in `.env` differs from the broker's, or the broker's access list refuses this machine | Restart the broker after changing `.env` (`make up`) |
| An operation fails after 30 seconds "not picked up" | The worker is not connected or busy with another operation | Check the service; operations run one at a time[^containers] |

# Limitations

- The worker runs only the fixed operations of the stack, for services that exist in it.
- After pulling a new version of the project, run `make serve-install` again and restart the
  service so it uses the new binary.

[^makefile]: `Makefile`: the `serve-install` target, which builds `bin/stackctl` and installs the unit for this folder.
[^service]: `scripts/stackctl-serve.service`: the systemd user service, restarted by itself, and the `enable-linger` hint.
[^tui-main]: `tui/main.go`: `stackctl serve` and its `stackctl serve:` log lines.
[^containers]: `broker/containers.go`: the host operations and failing one no worker picked up within 30 seconds.
