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
