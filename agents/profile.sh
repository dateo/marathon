# /etc/profile.d/10-claude-stack.sh
# Login shells source /etc/profile, which hard-resets PATH and discards the
# image's ENV PATH. /etc/profile.d is sourced after that reset, so this is the
# only reliable place to put the host Go toolchain back for login shells
# (tmux panes run $SHELL -l).
export GOROOT=/opt/host-go
export GOPATH="${GOPATH:-$HOME/go}"

for d in "$GOROOT/bin" "$GOPATH/bin"; do
  case ":$PATH:" in
    *":$d:"*) ;;
    *) PATH="$d:$PATH" ;;
  esac
done
unset d
export PATH

# /usr/local/bin goes first, ahead of the Go bin folders the agent can write
# to: /usr/local/bin/docker is the wrapper Bash(docker:*) is meant for, and a
# docker in ~/go/bin must not shadow it. Empty entries (the current folder)
# are dropped on the way.
rest=
old_ifs=$IFS
IFS=:
set -f
for d in $PATH; do
  [ -n "$d" ] && [ "$d" != /usr/local/bin ] && rest="$rest:$d"
done
set +f
IFS=$old_ifs
PATH="/usr/local/bin$rest"
unset d rest old_ifs
export PATH
