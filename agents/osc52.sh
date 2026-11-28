#!/bin/sh
# stack-osc52: send stdin to every terminal attached to this tmux server as an
# OSC 52 clipboard sequence. The web UI's terminal (xterm.js) copies it to the
# browser's clipboard.
b=$(base64 -w0)
for t in $(tmux list-clients -F '#{client_tty}'); do
  printf '\033]52;c;%s\007' "$b" > "$t" 2>/dev/null
done
