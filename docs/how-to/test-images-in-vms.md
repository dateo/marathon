---
type: Howto
title: "How does an agent test an image in a VM?"
description: "Let an agent boot and test a Linux image in QEMU through the qemu-mcp service: its tools, how drives, network cards and forwards work, KVM, limits and safety, and what to do when it does not work."
tags: [howto, qemu, kvm, vm, mcp, testing]
aliases: [qemu, qemu-mcp, kvm, virtual machine, vm_start, OVMF, UEFI]
status: stable
generated: {by: claude-code/opus-5-5, at: "2026-12-21T09:45:00Z"}
sources:
  - {id: qemu-main, resource: ../../qemu-mcp/main.go, title: "The server, its gateway key and the /live/ routes"}
  - {id: qemu-vm, resource: ../../qemu-mcp/vm.go, title: "The drive and network options, the checks and QEMU's command line"}
  - {id: qemu-machine, resource: ../../qemu-mcp/machine.go, title: "The console, QMP, stopping and the serial log"}
  - {id: qemu-tools, resource: ../../qemu-mcp/tools.go, title: "The MCP tools and the forward ports"}
  - {id: qemu-config, resource: ../../qemu-mcp/config.go, title: "The settings, their defaults and limits, and the allowed folders"}
  - {id: qemu-image, resource: ../../qemu-mcp/Dockerfile, title: "The image with QEMU, OVMF and qemu-img"}
  - {id: qemu-backing, resource: ../../qemu-mcp/image.go, title: "The check of a qcow2 image's backing chain and data file"}
  - {id: qemu-live, resource: ../../qemu-mcp/live.go, title: "/live/vms, /live/screen and /live/console for the live view"}
  - {id: broker-live, resource: ../../broker/live.go, title: "The broker's /api/live/vm, passed on with the gateway key"}
  - {id: qemu-input, resource: ../../qemu-mcp/input.go, title: "/live/input: a joined viewer's keys and pointer through QMP"}
  - {id: compose, resource: ../../compose.yaml, title: "The qemu-mcp service: user, network and confinement"}
  - {id: agents-config, resource: ../../scripts/agents-config.py, title: "Folders and KVM for qemu-mcp"}
  - {id: mcp-default, resource: ../../config/mcp-servers.default.json, title: "The qemu entry of the default MCP list"}
  - {id: env-example, resource: ../../.env.example, title: "The QEMU_* limits"}
---

# How does an agent test an image in a VM?

The `qemu-mcp` service runs QEMU VMs for the agents. An agent uses its MCP tools (server
`qemu`) to boot an image it built, follow the boot on the serial console, log in, run commands,
look at the screen and stop the VM. The agent itself needs no QEMU, no KVM and no privileges.[^qemu-main]

```mermaid
flowchart LR
  A[Agent claude-N] -- "MCP tools, gateway key" --> Q[qemu-mcp]
  Q -- "QEMU, /dev/kvm" --> V[VM]
  A -- "qemu-mcp:20000 → guest 443" --> V
  R[(Shared repositories)] --- A
  R --- Q
```

The service is built for testing Linux images: an appliance image, a live ISO, an installer
that writes to a disk.

# What does it need?

Nothing to set up for most installs. `make up` builds and starts `qemu-mcp` with the other
services. The agents get the `qemu` MCP server from the stack list (`config/mcp-servers.json`,
**MCP** page).

- **KVM:** with `/dev/kvm` on the host, `scripts/agents-config.py` gives `qemu-mcp` the device
  and the host's `kvm` group, and VMs run at full speed.[^agents-config] Without it, QEMU emulates the CPU,
  roughly 10 to 50 times slower. `vm_list` shows which one you have (`kvm`).
- **Images:** an image must be in the shared repositories (`SHARED_REPOS_DIR`) or in a folder
  of `agent-mounts.yaml`. `agents-config.py` gives `qemu-mcp` the same folders as the agents, so
  a path is the same in both. Files in `agent-mounts.yaml`, such as a kubeconfig, are not passed
  to `qemu-mcp`.

An install with its own `config/mcp-servers.json` from before needs the `qemu` entry in it: add
it on the **MCP** page (URL `http://qemu-mcp:8000/mcp`, header
`Authorization: Bearer ${MCP_GATEWAY_KEY}`), or copy it from `config/mcp-servers.default.json`.[^mcp-default]

# Which tools are there?

| Tool | What it does |
|---|---|
| `vm_start` | Starts a VM: name, memory, CPUs, firmware (`uefi` or `bios`), drives and network cards.[^qemu-tools] |
| `vm_list` | The VMs with their state, drives, forwards and console offset; whether KVM is there; the allowed folders. |
| `vm_console_read` | Reads the serial console from an offset, and can wait until a regular expression shows up (`login: $`). |
| `vm_console_send` | Types on the serial console, with Enter unless `no_enter`. Control characters work (`\u0003` is Ctrl-C). |
| `vm_screenshot` | A PNG of the VM's screen. |
| `vm_send_keys` | Presses keys on the VM's keyboard (`esc`, `ret`, `ctrl-alt-f2`), for boot menus and firmware setup. |
| `vm_stop` | Shuts the VM down with the power button, and ends it after a timeout or at once (`force`).[^qemu-machine] |
| `disk_create` | Makes an empty disk (`20G`), or a qcow2 overlay on a backing image. |
| `disk_info` | `qemu-img info` of an image, also while a VM uses it. |
| `disk_convert` | Converts an image, such as a VM's qcow2 disk to raw, so other tools can read its partitions. |

A Linux guest writes to the serial console only with `console=ttyS0` on its kernel command
line. Without it, use `vm_screenshot`.

You can watch a VM yourself: in the web UI's conversation, the panel button opens the **VM**
tab with the VM's screen and serial console live (see
[Use the web UI from your phone](use-the-web-ui-from-your-phone.md#how-do-i-watch-the-browser-vms-and-containers-beside-the-conversation)).
The broker reads them from `qemu-mcp`'s `/live/vms`, `/live/screen` and `/live/console`, which
need the same gateway key as the tools.[^qemu-live][^broker-live]

**Join** under the screen (or in its full screen) lets you work in the VM yourself: your mouse
and keyboard go to it, and **Paste** types text on its keyboard in the layout you pick (US or
German). For the mouse, every VM has a USB tablet, added last on QEMU's command line so the
drives and network cards keep their PCI slots and the guest its interface names. The
broker sends the input to `qemu-mcp`'s `POST /live/input` (keys as USB HID usages, the
pointer as a position on the picture).[^qemu-input]

# How are drives and network cards set?

Each drive is a file and the way the VM sees it (`as`):

- `nvme`, `sata` or `virtio`: a disk.
- `usb`: a USB stick.
- `cdrom`: an ISO, always read-only.

`boot` sets the boot order (1 first). `snapshot` throws away what the VM writes to the image
when it stops. Use it for a base image that must stay unchanged. Without it, the VM writes to
the file, so a disk keeps its state from one run to the next.

UEFI is OVMF with Secure Boot off. Its variables (boot entries) start fresh each time, unless
`efi_vars` names a file to keep them in.[^qemu-vm][^qemu-image]

Each network card uses QEMU's own user-mode network: the guest gets NAT and DHCP
(`10.0.2.0/24`) unless `net` names another network. A forward makes a guest port reachable from
the agents as `qemu-mcp:<port>`, with ports from `QEMU_FORWARD_PORTS` (`20000-20099`).
`restrict` cuts the card off from everything outside the VM; forwards still work.

An appliance test with a live ISO, a stick, an NVMe disk, an uplink and a LAN:

```json
{
  "name": "fw6d",
  "memory_mb": 4096,
  "drives": [
    {"path": "/home/dev/src/github.com/dateo/testudo/build/live.iso", "as": "cdrom", "boot": 1},
    {"path": "/home/dev/src/github.com/dateo/testudo/build/testudo.raw", "as": "usb", "snapshot": true},
    {"path": "/home/dev/src/github.com/dateo/testudo/build/ssd.qcow2", "as": "nvme", "boot": 2}
  ],
  "nics": [
    {"model": "e1000e"},
    {"net": "192.168.1.0/24", "forwards": [
      {"port": 20000, "guest": "192.168.1.1:443"},
      {"port": 20001, "guest": "192.168.1.1:22"}
    ]}
  ]
}
```

The agent then reaches the appliance's web UI as `https://qemu-mcp:20000` and its SSH as
`ssh -p 20001 root@qemu-mcp`.

# What are the limits?

These are set in `.env`; apply them with `make up`.[^env-example][^qemu-config]

| Setting | Default | What it limits |
|---|---|---|
| `QEMU_MAX_VMS` | 2 | VMs running at once, from all agents together |
| `QEMU_MAX_MEMORY_MB` | 8192 | Memory per VM, in MiB |
| `QEMU_MAX_CPUS` | 4 | CPUs per VM |
| `QEMU_FORWARD_PORTS` | 20000-20099 | Ports a forward may use |

A VM runs until an agent stops it, or until `qemu-mcp` restarts. Stop VMs when the test is done.

# How is it protected?

- **Who can use it:** only callers with the agents' gateway key (`MCP_GATEWAY_KEY`), on
  `mcp-net`. No port is published on the host.
- **Which files:** images, disks and UEFI variables must be inside the allowed folders, after
  symlinks. So must every file a qcow2 image names in its header: its backing file, the backing
  file's own, and so on, and an external data file. A backing file given as a protocol (`nbd:`,
  `http:`, `json:`) is refused. A backing file without a recorded format must be qcow2.
  `qemu-img` is always told the format, so it never guesses one.[^qemu-backing] `qemu-mcp` reads
  and writes nothing an agent could not read or write itself.
- **No shell:** QEMU and `qemu-img` start without a shell, and a key name cannot carry a monitor
  command.
- **Least privilege:** it runs as your host user (`HOST_UID`, `HOST_GID`), so disks it makes
  belong to you, with all capabilities dropped and `no-new-privileges`.[^compose] It gets only `/dev/kvm`,
  not privileged mode.
- **The guest network:** a guest reaches what `qemu-mcp` reaches, so the internet and
  `mcp-net`. The other services there want their own keys. Use `restrict` for a guest that
  should reach nothing.

# What if it does not work?

| Symptom | What to do |
|---|---|
| The agent has no `qemu` tools | The install has its own MCP list without `qemu`: add it, see above. |
| `vm_list` shows `"kvm": false` | Check `ls -l /dev/kvm` on the host, then run `make up`, which writes the device into `compose.agents.yaml`. |
| `path not allowed` | The image, or a backing file or data file it names, is outside the shared repositories and the folders of `agent-mounts.yaml`. `vm_list` shows the allowed folders. |
| `… has no backing format` | Make the overlay again with the backing format named (`qemu-img create -f qcow2 -b base.raw -F raw over.qcow2`, or `disk_create`). |
| `vm_start` fails with QEMU's message | QEMU's own error, such as an image in use by another VM or a wrong format. |
| The console stays empty | The guest does not write to `ttyS0`: add `console=ttyS0`, or use `vm_screenshot`. |
| `port … is in use` | Another VM forwards that port: pick another or stop it. |

The service's log: `docker compose logs qemu-mcp`. The serial output of each VM is also in
`/tmp/qemu-mcp/<name>/serial.log` inside the container.

[^qemu-main]: `qemu-mcp/main.go`: the server, its gateway key and the `/live/` routes.
[^qemu-vm]: `qemu-mcp/vm.go`: the drive and network options (OVMF with Secure Boot off, `efi_vars`, `10.0.2.0/24`, `restrict`), the checks and QEMU's command line.
[^qemu-machine]: `qemu-mcp/machine.go`: the console, QMP, stopping and `serial.log`.
[^qemu-tools]: `qemu-mcp/tools.go`: the tools, the forward ports and `port … is in use`.
[^qemu-config]: `qemu-mcp/config.go`: the settings from the environment, their defaults and limits, `QEMU_STATE_DIR` (`/tmp/qemu-mcp`) and `path not allowed`.
[^qemu-image]: `qemu-mcp/Dockerfile`: the image with QEMU, OVMF and `qemu-img`.
[^qemu-backing]: `qemu-mcp/image.go`: the check of a qcow2 image's backing chain and data file.
[^qemu-live]: `qemu-mcp/live.go`: `/live/vms`, `/live/screen` and `/live/console` for the web UI's live view.
[^qemu-input]: `qemu-mcp/input.go`: `/live/input`, keys and the pointer through QMP `input-send-event`; `qemu-mcp/vm.go`: the `usb-tablet`.
[^broker-live]: `broker/live.go`: the broker's `/api/live/vm/…`, which passes them on with the gateway key.
[^compose]: `compose.yaml`: the `qemu-mcp` service, its user, `mcp-net`, `cap_drop` and `no-new-privileges`.
[^agents-config]: `scripts/agents-config.py`: folders and KVM for `qemu-mcp`.
[^mcp-default]: `config/mcp-servers.default.json`: the `qemu` entry of the default MCP list.
[^env-example]: `.env.example`: `QEMU_MAX_VMS`, `QEMU_MAX_MEMORY_MB`, `QEMU_MAX_CPUS`, `QEMU_FORWARD_PORTS`.
