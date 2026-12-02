#!/bin/bash
# The docker command of the agents, installed as /usr/local/bin/docker in front
# of the real CLI at /usr/bin/docker. Claude Code auto-allows Bash(docker:*)
# (managed-settings.json), which is meant for Docker through docker-gate, where
# the user approves pulls, builds and starts. The real CLI can do more than
# that without a question: talk to any daemon the agent names with -H, a
# context or a buildx builder (ssh://host with the agent's SSH keys), run a
# plugin or alias from a config the agent wrote, and write files anywhere the
# agent may (docker cp, build -o, save -o, --cidfile, ...), such as a plugin
# into ~/.docker/cli-plugins or settings into ~/.claude. So this wrapper:
#   - only talks to docker-gate and refuses everything that picks another
#     daemon or builder;
#   - pins DOCKER_CONFIG to a root-owned, read-only folder baked into the
#     image, and gives buildx the default builder and a state folder made
#     fresh for each call, so no builder file written beforehand is read;
#   - lets the CLI write local files only inside the repositories
#     (DOCKER_BIND_ROOTS), never below a folder whose name starts with a dot.
# An argument form it cannot parse is refused. Calling /usr/bin/docker
# directly does not match Bash(docker:*) and gets Claude's normal prompt.
set -euo pipefail

# The real CLI. The tests run a copy with this line rewritten.
real=/usr/bin/docker
# PID 1's environment is the one Compose gave the container. The repository
# roots and HOME are read from there, not from this process: a caller could
# prefix DOCKER_BIND_ROOTS=/ or HOME=... to any docker command. The tests run a
# copy with this line rewritten.
environ=/proc/1/environ
# The read-only config folder (agents/Dockerfile).
config=/etc/docker-agent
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
for var in DOCKER_CONTEXT DOCKER_CONFIG BUILDX_CONFIG BUILDX_BUILDER; do
	if [ -n "${!var+set}" ]; then
		die "$var is set; this docker command only talks to docker-gate with its own settings, unset it."
	fi
done

# --- Where the CLI may write local files -----------------------------------

roots_loaded=
roots=()
home=

# pid1_env NAME prints NAME's value in PID 1's environment (nothing if unset
# or unreadable).
pid1_env() {
	local entry
	[ -r "$environ" ] || return 0
	while IFS= read -r -d '' entry; do
		if [[ $entry == "$1="* ]]; then
			printf '%s' "${entry#*=}"
			return 0
		fi
	done <"$environ" || true
}

load_roots() {
	[ -z "$roots_loaded" ] || return 0
	roots_loaded=1
	local list root resolved
	list=$(pid1_env DOCKER_BIND_ROOTS)
	home=$(pid1_env HOME)
	[ -n "$home" ] && home=$(realpath -m -- "$home")
	IFS=: read -r -a entries <<<"$list"
	for root in "${entries[@]}"; do
		# Like docker-gate: only absolute roots other than /.
		[[ $root == /* ]] || continue
		resolved=$(realpath -m -- "$root")
		[ "$resolved" != / ] || continue
		roots+=("$resolved")
	done
}

# check_out WHAT PATH refuses unless PATH, resolved from the current folder
# with its symlinks followed, lies in a repository root and no part of it below
# the root starts with a dot (.git, .claude, .env, ...). Anything under HOME's
# dot folders (~/.docker, ~/.claude, ~/.ssh) is refused even inside a root.
check_out() {
	local what=$1 path=$2 abs root rel
	[ -n "$path" ] || die "$what: the path is empty."
	load_roots
	[ ${#roots[@]} -gt 0 ] || die "$what $path: the repository roots are not known (DOCKER_BIND_ROOTS), so docker writes no local files."
	[ -n "$home" ] || die "$what $path: HOME is not known, so docker writes no local files."
	abs=$(realpath -m -- "$path")
	if [[ $abs == "$home"/.* ]]; then
		die "$what $path: docker writes no files below $home's dot folders."
	fi
	for root in "${roots[@]}"; do
		if [ "$abs" = "$root" ]; then
			return 0
		fi
		if [[ $abs == "$root"/* ]]; then
			rel=${abs#"$root"}
			if [[ $rel == */.* ]]; then
				die "$what $path: docker writes no files below a folder or file whose name starts with a dot (.git, .claude, ...)."
			fi
			return 0
		fi
	done
	die "$what $path: docker writes local files only inside the repositories (${roots[*]})."
}

# check_tree WHAT PATH is check_out for a folder that gets a whole tree of
# files whose names this wrapper cannot see (a build's local output, a copy of
# a folder's contents). That tree could hold .git/hooks, so the folder must not
# be a root or the top of a repository.
check_tree() {
	local what=$1 path=$2 abs root
	check_out "$what" "$path"
	abs=$(realpath -m -- "$path")
	[ -d "$abs" ] || return 0
	for root in "${roots[@]}"; do
		[ "$abs" != "$root" ] || die "$what $path: that is a repository root; name a subfolder."
	done
	if [ -e "$abs/.git" ]; then
		die "$what $path: that is the top of a repository, where the files could replace .git; name a subfolder."
	fi
}

# check_csv_dest WHAT VALUE checks every dest= of a buildx output or cache
# entry (comma-separated key=value fields). Quotes are CSV syntax this wrapper
# does not parse, so they are refused.
check_csv_dest() {
	local what=$1 value=$2 field key
	case $value in
	*'"'* | *$'\n'* | *$'\r'*) die "$what $value: quotes and line breaks are not allowed here." ;;
	esac
	IFS=, read -r -a fields <<<"$value"
	for field in "${fields[@]}"; do
		[[ $field == *=* ]] || die "$what $value: cannot parse \"$field\" (want key=value)."
		key=${field%%=*}
		key=${key//[[:space:]]/}
		if [ "${key,,}" = dest ]; then
			check_tree "$what" "${field#*=}"
		fi
	done
}

# out_build checks a build's -o/--output: "-" is stdout, a value without a
# comma or "type=" prefix is a local folder, anything else key=value fields.
out_build() {
	local what=$1 value=$2
	[ -n "$value" ] || die "$what: the value is empty."
	if [ "$value" = - ]; then
		return 0
	fi
	if [[ $value != *,* && $value != *'"'* && $value != type=* ]]; then
		check_tree "$what" "$value"
		return 0
	fi
	check_csv_dest "$what" "$value"
}

# out_cache checks --cache-to: a value without "=" names a registry ref.
out_cache() {
	local what=$1 value=$2
	[ -n "$value" ] || die "$what: the value is empty."
	if [[ $value != *=* && $value != *,* && $value != *'"'* ]]; then
		return 0
	fi
	check_csv_dest "$what" "$value"
}

out_file() {
	check_out "$1" "$2"
}

no_builder() {
	die "$1 is not allowed: builds go to docker-gate's daemon."
}

# scan ARGS... finds the options of out_opts (long option -> check), short_o
# (the check for -o, empty if the command has none) in every argument and
# runs their checks. bools and values are the command's one-letter flags
# without and with a value, for clusters such as -qo. A value taken by an
# option is scanned again as an argument of its own: if it was really an
# option (--tag -o --output=x), it is checked too. That only ever refuses
# more, never less.
declare -A out_opts=()
short_o=
bools=
values=
scan() {
	local arg name cluster c rest
	while [ $# -gt 0 ]; do
		arg=$1
		shift
		case $arg in
		--*=*)
			name=${arg%%=*}
			if [ -n "${out_opts[$name]:-}" ]; then
				"${out_opts[$name]}" "$name" "${arg#*=}"
			fi
			;;
		--?*)
			if [ -n "${out_opts[$arg]:-}" ]; then
				[ $# -gt 0 ] || die "$arg needs a value."
				"${out_opts[$arg]}" "$arg" "$1"
			fi
			;;
		-?*)
			cluster=${arg#-}
			while [ -n "$cluster" ]; do
				c=${cluster:0:1}
				rest=${cluster:1}
				if [ "$c" = o ] && [ -n "$short_o" ]; then
					if [ -n "$rest" ]; then
						"$short_o" -o "${rest#=}"
					else
						[ $# -gt 0 ] || die "-o needs a value."
						"$short_o" -o "$1"
					fi
					break
				elif [[ -n $bools && $bools == *"$c"* ]]; then
					cluster=$rest
				elif [[ -n $values && $values == *"$c"* ]]; then
					break
				else
					# A flag this wrapper does not know: the rest may be
					# its value or more flags, so an o in it is refused.
					if [ -n "$short_o" ] && [[ $rest == *o* ]]; then
						die "cannot parse $arg here; write -o on its own."
					fi
					break
				fi
			done
			;;
		esac
	done
}

reset_scan() {
	out_opts=()
	short_o=
	bools=
	values=
}

# --- Commands ----------------------------------------------------------------

check_build() {
	reset_scan
	out_opts=([--output]=out_build [--cache-to]=out_cache [--iidfile]=out_file [--metadata-file]=out_file [--builder]=no_builder)
	short_o=out_build
	bools=qD
	values=ftmc
	scan "$@"
}

check_save() {
	reset_scan
	out_opts=([--output]=out_file)
	short_o=out_file
	scan "$@"
}

check_cidfile() {
	reset_scan
	out_opts=([--cidfile]=out_file)
	scan "$@"
}

# is_container ARG tells docker cp's container:path from a local path, as the
# CLI does (splitCpArg): absolute paths and ./x:y are local.
is_container() {
	case $1 in
	/*) return 1 ;;
	*:*) [[ ${1%%:*} != .* ]] ;;
	*) return 1 ;;
	esac
}

# check_cp WHO ARGS: docker cp and docker compose cp. Only the bool options
# are known; the destination is the second operand.
check_cp() {
	local who=$1 arg src dest abs inner base
	shift
	local ops=() done=
	while [ $# -gt 0 ]; do
		arg=$1
		shift
		if [ -n "$done" ]; then
			ops+=("$arg")
			continue
		fi
		case $arg in
		--) done=1 ;;
		--archive | --follow-link | -h | --help) ;;
		--quiet) [ "$who" = docker ] || die "cannot parse $arg for compose cp." ;;
		--all | --dry-run) [ "$who" = compose ] || die "cannot parse $arg for docker cp." ;;
		--index=*) [ "$who" = compose ] || die "cannot parse $arg for docker cp." ;;
		--index)
			[ "$who" = compose ] || die "cannot parse $arg for docker cp."
			[ $# -gt 0 ] || die "--index needs a value."
			shift
			;;
		-) ops+=("$arg") ;;
		-*)
			local letters=aL
			[ "$who" = compose ] || letters=aLq
			[[ $arg =~ ^-[$letters]+$ ]] || die "cannot parse $arg for $who cp."
			;;
		*) ops+=("$arg") ;;
		esac
	done
	# Any other number of operands is an error of the CLI: nothing is written.
	[ ${#ops[@]} -eq 2 ] || return 0
	src=${ops[0]} dest=${ops[1]}
	if is_container "$dest" || [ "$dest" = - ]; then
		return 0
	fi
	check_out "$who cp" "$dest"
	abs=$(realpath -m -- "$dest")
	[ -d "$abs" ] || return 0
	# Into an existing folder the CLI writes the source's last name, or with
	# SRC/. the source folder's contents, whose names it does not show.
	if is_container "$src"; then
		inner=${src#*:}
	else
		inner=$src
	fi
	while [[ $inner == */ && $inner != / ]]; do
		inner=${inner%/}
	done
	if [[ $inner == . || $inner == */. || $inner == / || -z $inner ]]; then
		check_tree "$who cp" "$dest"
		return 0
	fi
	base=${inner##*/}
	check_out "$who cp" "$abs/$base"
}

# docker compose: global options before the subcommand, a known subcommand,
# and the subcommands that write local files.
check_compose() {
	local arg sub=
	for arg in "$@"; do
		case $arg in
		--builder | --builder=*) no_builder --builder ;;
		esac
	done
	while [ $# -gt 0 ]; do
		arg=$1
		case $arg in
		-f | --file | -p | --project-name | --project-directory | --env-file | --profile | --ansi | --progress | --parallel)
			[ $# -gt 1 ] || die "$arg needs a value."
			shift 2
			continue
			;;
		--file=* | --project-name=* | --project-directory=* | --env-file=* | --profile=* | --ansi=* | --progress=* | --parallel=*) ;;
		-f?* | -p?*) ;;
		--all-resources | --compatibility | --dry-run | -h | --help) ;;
		-*) die "the compose option $arg is not known to this docker command." ;;
		*)
			sub=$arg
			shift
			break
			;;
		esac
		shift
	done
	[ -n "$sub" ] || return 0
	case $sub in
	attach | build | commit | create | down | events | exec | images | kill | logs | ls | pause | port | ps | publish | pull | push | restart | rm | run | scale | start | stats | stop | top | unpause | up | version | volumes | wait | watch) ;;
	cp) check_cp compose "$@" ;;
	config | convert)
		reset_scan
		out_opts=([--output]=out_file)
		short_o=out_file
		bools=q
		scan "$@"
		;;
	export) check_save "$@" ;;
	*) die "docker compose $sub is not known to this docker command." ;;
	esac
}

# docker buildx and docker builder (the same command once buildx is
# installed): the default builder only, no bake, and only the subcommands that
# build, read or prune.
check_buildx() {
	local cmd=$1 arg sub
	shift
	while [ $# -gt 0 ]; do
		case $1 in
		-D | --debug | -h | --help) shift ;;
		--builder | --builder=*) no_builder --builder ;;
		-*) die "the docker $cmd option $1 is not known to this docker command." ;;
		*) break ;;
		esac
	done
	[ $# -gt 0 ] || return 0
	sub=$1
	shift
	case $sub in
	build | b) check_build "$@" ;;
	ls | du | prune | version)
		for arg in "$@"; do
			case $arg in
			--builder | --builder=*) no_builder --builder ;;
			esac
		done
		;;
	imagetools)
		reset_scan
		out_opts=([--metadata-file]=out_file [--builder]=no_builder)
		scan "$@"
		;;
	inspect)
		for arg in "$@"; do
			case $arg in
			-D | --debug | -h | --help) ;;
			*) die "docker $cmd inspect takes no builder name or option here: builds go to docker-gate's daemon." ;;
			esac
		done
		;;
	history)
		case ${1:-} in
		ls | inspect | logs | rm | -h | --help | "") ;;
		*) die "docker $cmd history ${1:-} is not allowed: only ls, inspect, logs and rm." ;;
		esac
		reset_scan
		out_opts=([--output]=out_file [--builder]=no_builder)
		short_o=out_file
		scan "$@"
		;;
	*) die "docker $cmd $sub is not allowed: builds go to docker-gate's daemon on the default builder (build, ls, du, prune, version, imagetools, inspect, history pass)." ;;
	esac
}

# check ARGS: global options, then the command.
check() {
	local cmd sub
	# Global options come before the command. Only those that cannot change
	# the daemon are let through; everything else (-H, --host, -c,
	# --context, --config, the TLS options, combined short flags such as
	# -DH) is refused.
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
	cmd=$1
	shift
	case $cmd in
	context) die "docker context is not allowed: this docker command only talks to docker-gate." ;;
	login | logout) die "docker $cmd is not allowed: the agents' docker keeps no registry credentials; it pulls public images through docker-gate." ;;
	trust) die "docker trust is not allowed: it writes keys, and the agents' docker keeps none." ;;
	buildx | builder) check_buildx "$cmd" "$@" ;;
	build) check_build "$@" ;;
	cp) check_cp docker "$@" ;;
	save | export) check_save "$@" ;;
	run | create) check_cidfile "$@" ;;
	compose) check_compose "$@" ;;
	container | image)
		while [ $# -gt 0 ]; do
			case $1 in
			-h | --help) shift ;;
			-*) die "the docker $cmd option $1 is not known to this docker command." ;;
			*) break ;;
			esac
		done
		[ $# -gt 0 ] || return 0
		sub=$1
		shift
		case $cmd/$sub in
		container/cp) check_cp docker "$@" ;;
		container/export | image/save) check_save "$@" ;;
		container/run | container/create) check_cidfile "$@" ;;
		image/build) check_build "$@" ;;
		esac
		;;
	esac
}
check "$@"

# buildx keeps its builders under BUILDX_CONFIG and reads a builder file named
# "default" there before the daemon's own builder. A folder made for this call
# alone holds none, whatever was written before.
buildx_state=$(mktemp -d /tmp/docker-agent-buildx.XXXXXXXX)
trap 'rm -rf -- "$buildx_state"' EXIT
export DOCKER_CONFIG=$config BUILDX_CONFIG=$buildx_state BUILDX_BUILDER=default

status=0
"$real" "$@" || status=$?
exit "$status"
