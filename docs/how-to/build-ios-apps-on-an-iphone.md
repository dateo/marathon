---
type: Howto
title: "How does an agent build and run an iOS app on my iPhone?"
description: "Let the agents build, install, launch and read the logs of xtool (SwiftPM) iOS apps on the iPhone attached to this machine through the xtools-mcp service, and optionally see and use its screen: switching it on, the one-time sign-in and SDK, the projects file, device control, and what to do when it does not work."
tags: [howto, ios, iphone, xtool, xtools-mcp, mcp]
aliases: [iPhone, iOS device, xtool, xtools-mcp, IOS_DEVICE, usbmuxd, build on the phone]
status: draft
generated: {by: claude-code/opus-5-5, at: "2026-12-11T18:05:00Z"}
sources:
  - {id: compose-ios, resource: ../../compose.ios.yaml, title: "The xtools-mcp service, its mounts and its token"}
  - {id: dockerfile, resource: ../../xtools-mcp/Dockerfile, title: "The pinned xtools-mcp image"}
  - {id: agents-config, resource: ../../scripts/agents-config.py, title: "The IOS_DEVICE switch, COMPOSE_FILE, the folders and the MCP entry"}
  - {id: mcp-default, resource: ../../config/mcp-servers.default.json, title: "The xtools entry of the MCP list"}
  - {id: example, resource: ../../config/xtools-mcp.example.json, title: "The projects file"}
  - {id: env-example, resource: ../../.env.example, title: "The IOS_DEVICE switch and its default"}
  - {id: usbmuxd-folder, resource: ../../scripts/usbmuxd-folder.sh, title: "usbmuxd's socket in a folder of its own, for xtools-mcp"}
  - {id: upstream, resource: "https://github.com/dateo/xtools-mcp", title: "xtools-mcp: tools, configuration and troubleshooting"}
---

# How does an agent build and run an iOS app on my iPhone?

Switch on `IOS_DEVICE`, plug the iPhone into this machine, and name the projects the agents may
build. The agents then get the MCP server **xtools** with seven tools: `status`, `build`, `run`
(build and install), `launch`, `logs`, `build_log` and `uninstall`.[^upstream] With device
control on, they can also see and use the screen (see "Let the agents see and use the screen"). They build with
[xtool](https://github.com/xtool-org/xtool), so this works for SwiftPM projects with an
`xtool.yml`, not for Xcode projects (`.xcodeproj`).

The service is `xtools-mcp` (compose.ios.yaml), on the stack's MCP network only, with the stack's
`MCP_GATEWAY_KEY` as its token.[^compose-ios] The image is a release of xtools-mcp, pinned by
digest.[^dockerfile] It reaches the phone through the host's usbmuxd
socket, in a folder of its own that the service mounts read-only; nothing else of the host's
`/var/run` is in its reach, and nothing about the phone is exposed outside the stack.

> **Warning:** a build runs the project's own code (`Package.swift`, build plugins) in the
> container that holds your Apple sign-in and the phone's connection. Whoever can change a listed
> project can take over that Apple account. Read
> [What can a project reach during a build?](#what-can-a-project-reach-during-a-build) before
> you switch this on.

## Switch it on

1. On the host, install usbmuxd and plug the iPhone in. Unlock it and tap **Trust** when it asks.

   ```sh
   sudo apt install usbmuxd
   sudo scripts/usbmuxd-folder.sh
   ls -l /run/usbmuxd-socket/   # usbmuxd: the socket, while a phone is plugged in
   ```

   usbmuxd exits when the last phone is unplugged and makes a new socket when one is plugged
   in. `usbmuxd-folder.sh` (once; running it again changes nothing) makes the folder
   `/run/usbmuxd-socket` at boot and has `usbmuxd.service` link each new socket into it, so
   xtools-mcp sees the phone again after a replug.[^usbmuxd-folder]

2. Copy the projects file and name your projects. A path is the path **inside the agents**
   (the shared repositories are under `/home/<USER_NAME>/src/repos` by default, or `REPOS_TARGET`;
   folders of `agent-mounts.yaml` keep their targets).[^example]

   ```sh
   cp config/xtools-mcp.example.json config/xtools-mcp.json
   ```

   ```json
   {
     "projects": {
       "testudo-ios": { "path": "/home/developer/src/repos/dateo/testudo-ios" }
     }
   }
   ```

   The agents can build only these projects. The file is yours (git ignores it).

3. Set `IOS_DEVICE=on` in `.env` (or in stackctl's Env tab; the web UI's **Settings** page shows
   it under **iPhone for agents** but does not change it) and run `make up`.[^env-example]

`make up` then adds compose.ios.yaml to `COMPOSE_FILE`, gives xtools-mcp the folders of
`agent-mounts.yaml`, and switches the **xtools** entry on in `config/mcp-servers.json`. If that file
does not exist yet, it is written from the default list, where the entry is off.[^agents-config][^mcp-default] It warns when
`config/xtools-mcp.json` or `/run/usbmuxd-socket` is missing. Compose cannot start the service
without either.

## Sign in and install the SDK once

xtool needs an Apple sign-in to sign apps and the iOS SDK (from Xcode) to build them. Both are
kept in the `xtools-data` volume, so you do this once. Run the commands on the host, in the
stack's folder. The container sees only the shared repositories and the folders of
`agent-mounts.yaml`, at their paths in the agents, so a file you name must be in one of them or
mounted for the one command.

1. **Sign in** with an App Store Connect API key with the **App Manager** role. Mount the folder
   with the key read-only, and give xtool the path inside the container:

   ```sh
   docker compose run --rm -it -v ~/keys:/keys:ro --entrypoint xtool xtools-mcp auth login --mode key
   # Key path: /keys/AuthKey_<Key ID>.p8
   docker compose run --rm --entrypoint xtool xtools-mcp auth status   # Logged in.
   ```

   A password sign-in (`--mode password`) asks for your two-factor code instead.

2. **Install the SDK.** Download the Xcode `.xip` from
   [developer.apple.com/download](https://developer.apple.com/download/all/) (xtool 1.24 works
   with Xcode 27.1 and 27.2), move it into a mounted folder, and install it:

   ```sh
   docker compose run --rm -it --entrypoint xtool xtools-mcp sdk install /home/<you>/src/repos/Xcode_27.2.xip
   ```

   The install unpacks all of Xcode and keeps a copy in the volume: leave several tens of GB
   free on the disk. Afterwards the `.xip` can go.

The agent's `status` tool then shows the SDK as installed, the sign-in as true and the phone.
Ask an agent, for example "run testudo-ios on my iPhone". It calls `status`, then `run`. The
first build of a project takes several minutes.

## Let the agents see and use the screen

Device control is off by default. Add `device_control` to `config/xtools-mcp.json` and recreate
the service (`docker compose up -d --force-recreate xtools-mcp`):

```json
{
  "device_control": {
    "bundle_ids": ["com.apple.Preferences"],
    "ddi_dir": "/home/developer/src/repos/ios-ddi"
  },
  "projects": { "testudo-ios": { "path": "/home/developer/src/repos/dateo/testudo-ios" } }
}
```

The agents then also get:

- `screenshot`;
- `tap` and `swipe`, in pixels of the screenshot;
- `press_button` (home, lock, volume);
- `set_pasteboard`, which is how they type: paste into a field;
- `kill`;
- `launch` for the projects and for the apps in `bundle_ids`.

`launch` no longer goes through xtool, so it works on a recent iOS.[^upstream]

It needs iOS 17.4 or newer, with Developer Mode on. xtools-mcp opens the phone's developer tunnel
itself, in user space, and mounts the developer disk image:

- `screenshot`, `launch` and `kill` work with the image it downloads.
- `tap`, `swipe` and `press_button` need the image of the phone's iOS (iOS 27 or newer). Take it
  from the Xcode `.xip` you installed the SDK from: `iOS_DDI.dmg` in
  `XcodeSystemResources.pkg`.
- Put its `Restore` folder in `ddi_dir`. That folder must be in the shared repositories, so the
  service sees it at the same path.

`status` shows which image is mounted.

## What can a project reach during a build?

Everything xtools-mcp can. `build` and `run` call `xtool dev build` and `xtool dev run` in the
project's folder, and SwiftPM compiles and runs `Package.swift` and every build plugin of the
package and its dependencies. On Linux, SwiftPM runs them without a sandbox. They run in the one
`xtools-mcp` container, as `HOST_UID`, with:[^compose-ios]

- `/data` (the `xtools-data` volume): xtool's Apple sign-in, the App Store Connect key or the
  password session, and the signing certificates;
- the usbmuxd socket, so the attached iPhone;
- the shared repositories, read and write;
- `XTOOLS_MCP_TOKEN` in the environment, which is the stack's `MCP_GATEWAY_KEY` (the agents
  have it anyway);
- the MCP network, which reaches the internet.

So an agent that edits a listed project, or a dependency it adds, can read the Apple
credentials, sign and upload apps under your account, use the phone, and send any of it out.
Prompt injection that reaches an agent can do the same. Until this is fixed:

- List in `config/xtools-mcp.json` only projects you would let an agent sign and upload under
  your Apple account, and review new SwiftPM dependencies and plugins before a build.
- Prefer an App Store Connect API key with only the role xtool needs, which you can revoke
  without touching the account; revoke it if you suspect a build.
- Keep `IOS_DEVICE=off` when you do not need the phone.

The fix belongs in xtools-mcp: compile in a separate container (or user) that has the repository
and the SDK read-only, but not `/data`'s sign-in, the usbmuxd socket or the token, with
`xtool dev build`, which neither signs nor needs the device; then sign, install and upload the
finished `.app` in the privileged container, which never runs project code. Without a separate
container, the build user must not be able to read `/data`, and the service must drop the token
from the build's environment. See [Security model](../architecture/security.md#how-far-does-isolation-between-agents-go).

## Switch it off

Set `IOS_DEVICE=off` and run `make up`. The service leaves `COMPOSE_FILE` and the **xtools** entry
is switched off again, unless you changed it on the MCP page. The sign-in and the SDK stay in the
volume; `docker volume rm` removes them.

## When it does not work

- **The agent has no xtools tools.** Check that the MCP page shows **xtools** as on, and start a
  new session: running sessions keep the MCP list they started with.
- **`status` shows no device.** Unlock the phone and trust this computer. Then run
  `idevice_id -l` on the host. If the host does not list the phone either, restart usbmuxd
  (`sudo systemctl restart usbmuxd`) and plug it in again. If the host lists it but `status`
  does not, check that `/run/usbmuxd-socket/usbmuxd` is a socket (`ls -l`); if it is missing,
  run `sudo scripts/usbmuxd-folder.sh` again.
- **"Could not read file" or "No such file or directory" for a key or an `.xip`.** The path is
  the host's, not the container's: see the mounts under "Sign in and install the SDK once".
- **Builds fail with "permission denied" in `.build` or `xtool/`.** The service runs as
  `HOST_UID:HOST_GID`, the owner of the shared repositories. Check those values in `.env`.
- **`launch` fails on a recent iOS.** Without device control, `launch` goes through xtool, which
  does not mount the developer disk image. Turn on device control, or open the app on the phone
  yourself. `run` has installed it.
- **`tap` fails: "'com.apple.coredevice.hid.indigo' is not available in RSD".** The mounted disk
  image is older than the phone's iOS. Put the matching `Restore` folder in `ddi_dir` (see "Let
  the agents see and use the screen") and recreate the service.
- **Signing fails.** Run `auth status` (see above). An API key needs the App Manager role, and
  the bundle ID gets xtool's `XTL-<team>.` prefix.

The service's log: `docker compose logs xtools-mcp`. The xtools-mcp project's troubleshooting
page has more.[^upstream]

[^usbmuxd-folder]: `scripts/usbmuxd-folder.sh`: `/etc/tmpfiles.d/usbmuxd-socket.conf` (the folder) and `/etc/systemd/system/usbmuxd.service.d/socket-folder.conf` (the link after each start).
[^compose-ios]: `compose.ios.yaml`: the service, usbmuxd's socket folder (read-only, `USBMUXD_SOCKET_ADDRESS`), the repositories, the projects file, the `xtools-data` volume and `XTOOLS_MCP_TOKEN` from `MCP_GATEWAY_KEY`.
[^dockerfile]: `xtools-mcp/Dockerfile`: the released image, pinned by tag and digest.
[^example]: `config/xtools-mcp.example.json`: the projects file.
[^env-example]: `.env.example`: `IOS_DEVICE=off` by default.
[^agents-config]: `scripts/agents-config.py`: `ios_text`, `switch_ios_mcp` and `ios_problems`.
[^mcp-default]: `config/mcp-servers.default.json`: the entry `xtools`, off until the switch turns it on.
[^upstream]: dateo/xtools-mcp on GitHub: its README, the tool reference and the troubleshooting page.
