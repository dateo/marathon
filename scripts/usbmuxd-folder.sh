#!/bin/sh
# usbmuxd-folder.sh: give the host's usbmuxd socket a folder of its own,
# /run/usbmuxd-socket, which compose.ios.yaml mounts into xtools-mcp. Run
# once with sudo; running it again changes nothing.
#
# usbmuxd exits when the last iPhone is unplugged and starts again with a
# new /var/run/usbmuxd when one is plugged in. A container that mounts that
# socket file keeps the old one and loses the phone. The folder stays from
# boot on: after each start, usbmuxd.service links its new socket into it,
# so the container sees the phone again, and only the socket, not the rest
# of the host's /var/run.
set -eu
dir=/run/usbmuxd-socket
if [ "$(id -u)" != 0 ]; then
	echo "usbmuxd-folder.sh: run it with sudo" >&2
	exit 1
fi

cat >/etc/tmpfiles.d/usbmuxd-socket.conf <<CONF
# The folder xtools-mcp mounts (marathon, compose.ios.yaml): usbmuxd's socket,
# which usbmuxd.service links into it (usbmuxd.service.d/socket-folder.conf).
d $dir 0755 root root -
CONF

mkdir -p /etc/systemd/system/usbmuxd.service.d
cat >/etc/systemd/system/usbmuxd.service.d/socket-folder.conf <<'CONF'
# marathon, scripts/usbmuxd-folder.sh: link usbmuxd's socket into
# /run/usbmuxd-socket after each start, for xtools-mcp.
[Service]
# A socket a dead usbmuxd left behind; usbmuxd makes a new one.
ExecStartPre=-/bin/rm -f /var/run/usbmuxd
ExecStartPost=/bin/sh -c 'for i in $$(seq 100); do if [ -S /var/run/usbmuxd ]; then exec ln -f /var/run/usbmuxd /run/usbmuxd-socket/usbmuxd; fi; sleep 0.1; done; echo "usbmuxd-folder: no socket after 10 s" >&2'
CONF

systemd-tmpfiles --create /etc/tmpfiles.d/usbmuxd-socket.conf
systemctl daemon-reload
if systemctl -q is-active usbmuxd; then
	systemctl restart usbmuxd
fi
echo "usbmuxd-folder.sh: $dir is ready; with an iPhone plugged in, $dir/usbmuxd is usbmuxd's socket"
