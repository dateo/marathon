#!/bin/sh
# The docker command of the agents, installed as /usr/local/bin/docker in front
# of the real CLI at /usr/bin/docker. Claude Code auto-allows Bash(docker:*)
# (managed-settings.json), which is meant for Docker through docker-gate, where
# the user approves pulls, builds and starts. The real CLI would also talk to
# any daemon the agent names with -H, a context or a buildx builder, such as
# ssh://host with the agent's SSH keys, without the gate and without a
# question. So this wrapper refuses everything that picks another daemon and
# hands the rest to the real CLI. Calling /usr/bin/docker directly does not
# match Bash(docker:*) and gets Claude's normal permission prompt.
set -eu

# The real CLI. The tests run a copy with this line rewritten.
real=/usr/bin/docker
gate=tcp://docker-gate:2375

die() {
	printf 'docker: %s\n' "$*" >&2
	exit 1
}

if [ -z "${DOCKER_HOST:-}" ]; then
	die "Docker for the agents is off (DOCKER_HOST is not set). The user switches it on with DOCKER_FOR_AGENTS=on in .env and make up."
fi
if [ "$DOCKER_HOST" != "$gate" ]; then
	die "DOCKER_HOST is $DOCKER_HOST; this docker command only talks to docker-gate ($gate)."
fi
for var in DOCKER_CONTEXT DOCKER_CONFIG BUILDX_BUILDER; do
	if eval "[ -n \"\${$var+set}\" ]"; then
		die "$var is set; this docker command only talks to docker-gate, unset it."
	fi
done

# A buildx builder can be any daemon, and --builder is taken by docker build,
# docker buildx and docker compose build alike, so it is refused anywhere.
for arg in "$@"; do
	case $arg in
	--builder | --builder=*) die "--builder is not allowed: builds go to docker-gate's daemon." ;;
	esac
done

# Global options come before the command. Only those that cannot change the
# daemon are let through; everything else (-H, --host, -c, --context,
# --config, the TLS options, combined short flags such as -DH) is refused.
# check works on its own copy of the arguments, which reach the real CLI
# unchanged.
check() {
	while [ $# -gt 0 ]; do
		case $1 in
		-D | --debug | -v | --version | -h | --help | --log-level=*) ;;
		-l | --log-level)
			[ $# -gt 1 ] || die "$1 needs a value."
			shift
			;;
		-*) die "the global option $1 is not allowed: this docker command only talks to docker-gate." ;;
		*) break ;;
		esac
		shift
	done
	[ $# -gt 0 ] || return 0
	case $1 in
	context) die "docker context is not allowed: this docker command only talks to docker-gate." ;;
	buildx)
		shift
		while [ $# -gt 0 ]; do
			case $1 in
			create | use) die "docker buildx $1 is not allowed: builds go to docker-gate's daemon." ;;
			-*) ;;
			*) break ;;
			esac
			shift
		done
		;;
	esac
}
check "$@"

exec "$real" "$@"
