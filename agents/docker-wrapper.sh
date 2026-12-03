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
#     (DOCKER_BIND_ROOTS), never below a folder whose name starts with a dot;
#   - lets it read local files (docker cp into a container, build contexts,
#     Dockerfiles, secrets, env files, image tarballs) by the same rule, and
#     refuses --ssh and secrets from the environment;
#   - resolves a compose project before it is built, started or stopped and
#     refuses providers (local programs), models, watch and the local paths
#     above (docker-compose-check.sh, sourced from /usr/local/lib/docker-agent).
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
# The docker compose checks (agents/docker-compose-check.sh), sourced below.
# The tests run a copy with this line rewritten.
compose_check=/usr/local/lib/docker-agent/compose-check.sh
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
# Work from the physical folder, and tell the real CLI so: compose walks up
# $PWD for compose.yaml and .env, and the checks below resolve the physical
# path. With a symlinked $PWD the two would read different folders.
gone="the current folder is gone or unreadable; cd into a repository first."
cd -P . 2>/dev/null || die "$gone"
PWD=$(pwd -P 2>/dev/null) || die "$gone"
# A deleted current folder can give "."; nothing can be checked against that.
[[ $PWD == /* ]] || die "$gone"
export PWD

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

# check_path VERB WHAT PATH refuses unless PATH, resolved from the current
# folder with its symlinks followed, lies in a repository root. Anything under
# HOME's dot folders (~/.docker, ~/.claude, ~/.ssh) is refused even inside a
# root. For files the CLI writes (check_out, VERB "writes") no part of the
# path below the root may start with a dot either (.git/hooks, .claude, ...).
# Files it reads and hands to the daemon, a build or a container (check_src,
# VERB "reads") may: the agent reads a repository's .env or .github anyway.
check_path() {
	local verb=$1 what=$2 path=$3 abs root rel
	[ -n "$path" ] || die "$what: the path is empty."
	load_roots
	[ ${#roots[@]} -gt 0 ] || die "$what $path: the repository roots are not known (DOCKER_BIND_ROOTS), so docker $verb no local files."
	[ -n "$home" ] || die "$what $path: HOME is not known, so docker $verb no local files."
	abs=$(realpath -m -- "$path")
	if [[ $abs == "$home"/.* ]]; then
		die "$what $path: docker $verb no files below $home's dot folders."
	fi
	for root in "${roots[@]}"; do
		if [ "$abs" = "$root" ]; then
			return 0
		fi
		if [[ $abs == "$root"/* ]]; then
			rel=${abs#"$root"}
			if [ "$verb" = writes ] && [[ $rel == */.* ]]; then
				die "$what $path: docker $verb no files below a folder or file whose name starts with a dot (.git, .claude, .env, ...)."
			fi
			return 0
		fi
	done
	die "$what $path: docker $verb local files only inside the repositories (${roots[*]})."
}

check_out() {
	check_path writes "$@"
}

check_src() {
	check_path reads "$@"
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
	local what=$1 value=$2 field
	csv_fields "$what" "$value"
	for field in "${fields[@]}"; do
		[[ $field == *=* ]] || die "$what $value: cannot parse \"$field\" (want key=value)."
		if [ "$(csv_key "$field")" = dest ]; then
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

# --- Local files the CLI reads ------------------------------------------------

# in_file checks a file the CLI reads (--env-file, -f, ...); "-" is stdin.
in_file() {
	[ "$2" = - ] || check_src "$1" "$2"
}

# csv_fields WHAT VALUE splits key=value fields into fields; quotes are CSV
# syntax this wrapper does not parse, so they are refused.
csv_fields() {
	case $2 in
	*'"'* | *$'\n'* | *$'\r'*) die "$1 $2: quotes and line breaks are not allowed here." ;;
	esac
	IFS=, read -r -a fields <<<"$2"
}

# csv_key FIELD prints the field's key, lower case and without spaces.
csv_key() {
	local key=${1%%=*}
	key=${key//[[:space:]]/}
	printf '%s' "${key,,}"
}

# check_ctx WHAT CONTEXT [named]: a build context is a URL (built from the
# network) or a local folder; a named context may also be an image, a service
# or a target. oci-layout:// and other schemes are refused.
check_ctx() {
	case $2 in
	http://* | https://* | git://* | ssh://* | git@*) return 0 ;;
	docker-image://* | service:* | target:*) [ -z "${3:-}" ] || return 0 ;;
	*://*) die "$1 $2: this kind of context is not allowed here (only URLs and folders in the repositories)." ;;
	esac
	check_src "$1" "$2"
}

in_named_ctx() {
	[[ $2 == ?*=?* ]] || die "$1 $2: cannot parse (want name=context)."
	check_ctx "$1" "${2#*=}" named
}

in_secret() {
	local field key type= src= env=
	csv_fields "$1" "$2"
	for field in "${fields[@]}"; do
		[[ $field == *=* ]] || die "$1 $2: cannot parse \"$field\" (want key=value)."
		key=$(csv_key "$field")
		case $key in
		id) ;;
		type) type=${field#*=} ;;
		src | source) src=${field#*=} ;;
		env) env=1 ;;
		*) die "$1 $2: cannot parse the key \"$key\"." ;;
		esac
	done
	if [ -n "$env" ] || [[ -n $type && $type != file ]]; then
		die "$1 $2: secrets from the environment are not allowed; name a file in the repositories with src=."
	fi
	# Without src= buildx reads the environment variable named by id=, or a
	# file of that name.
	[ -n "$src" ] || die "$1 $2: name the secret's file with src= (a file in the repositories)."
	check_src "$1" "$src"
}

no_ssh() {
	die "$1 is not allowed: it hands the build the agent's SSH keys or SSH agent."
}

# in_cache_from: a value without "=" is a registry ref; src= is a local folder.
in_cache_from() {
	local field
	if [[ $2 != *=* && $2 != *,* && $2 != *'"'* ]]; then
		return 0
	fi
	csv_fields "$1" "$2"
	for field in "${fields[@]}"; do
		if [[ $field == *=* && $(csv_key "$field") == src ]]; then
			check_src "$1" "${field#*=}"
		fi
	done
}

# in_policy: every filename= of a build policy is a local file.
in_policy() {
	local field
	csv_fields "$1" "$2"
	for field in "${fields[@]}"; do
		if [[ $field == *=* && $(csv_key "$field") == filename ]]; then
			check_src "$1" "${field#*=}"
		fi
	done
}

# sec_opt: --security-opt seccomp=FILE reads a seccomp profile.
sec_opt() {
	local value
	case $2 in
	seccomp=* | seccomp:*) value=${2:8} ;;
	*) return 0 ;;
	esac
	case $value in
	unconfined | builtin) ;;
	*) check_src "$1" "$value" ;;
	esac
}

# scan ARGS... finds the options of out_opts (long option -> check) and
# short_opts (letter -> check, such as o for -o) in every argument and runs
# their checks. bools and values are the command's one-letter flags without
# and with a value, for clusters such as -qo. A value taken by an option is
# scanned again as an argument of its own: if it was really an option (--tag
# -o --output=x), it is checked too. That only ever refuses more, never less.
declare -A out_opts=() short_opts=()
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
				if [ -n "${short_opts[$c]:-}" ]; then
					if [ -n "$rest" ]; then
						"${short_opts[$c]}" "-$c" "${rest#=}"
					else
						[ $# -gt 0 ] || die "-$c needs a value."
						"${short_opts[$c]}" "-$c" "$1"
					fi
					break
				elif [[ -n $bools && $bools == *"$c"* ]]; then
					cluster=$rest
				elif [[ -n $values && $values == *"$c"* ]]; then
					break
				else
					# A flag this wrapper does not know: the rest may be
					# its value or more flags, so a checked letter in it
					# is refused.
					for c in "${!short_opts[@]}"; do
						if [[ $rest == *"$c"* ]]; then
							die "cannot parse $arg here; write -$c on its own."
						fi
					done
					break
				fi
			done
			;;
		esac
	done
}

reset_scan() {
	out_opts=()
	short_opts=()
	bools=
	values=
}

# --- Commands ----------------------------------------------------------------

# The build's long options that take a value; the others it knows are flags.
build_values=" --add-host --allow --annotation --attest --build-arg --build-context --builder --cache-from --cache-to --call --cgroup-parent --file --iidfile --label --metadata-file --network --no-cache-filter --output --platform --policy --progress --provenance --resource --sbom --secret --shm-size --ssh --tag --target --ulimit --memory --memory-swap --cpu-shares --cpu-period --cpu-quota --cpuset-cpus --cpuset-mems --isolation --security-opt "
build_flags=" --check --debug --load --no-cache --pull --push --quiet --compress --force-rm --rm --squash --disable-content-trust --help "

check_build() {
	reset_scan
	out_opts=([--output]=out_build [--cache-to]=out_cache [--iidfile]=out_file [--metadata-file]=out_file
		[--builder]=no_builder [--file]=in_file [--build-context]=in_named_ctx [--secret]=in_secret
		[--ssh]=no_ssh [--cache-from]=in_cache_from [--policy]=in_policy)
	short_opts=([o]=out_build [f]=in_file)
	bools=qDh
	values=tmc
	scan "$@"
	build_context "$@"
}

# build_context ARGS checks the build's operand, the context: "-" (stdin), a
# URL or a folder in the repositories. Options it does not know are refused,
# as it could not tell their values from the operand.
build_context() {
	local arg cluster c operands=()
	while [ $# -gt 0 ]; do
		arg=$1
		shift
		case $arg in
		--)
			operands+=("$@")
			break
			;;
		--*=*) ;;
		--*)
			if [[ $build_values == *" $arg "* ]]; then
				if [ $# -gt 0 ]; then shift; fi
			elif [[ $build_flags != *" $arg "* ]]; then
				die "cannot parse $arg for docker build; write it as $arg=VALUE if it takes a value."
			fi
			;;
		-) operands+=(-) ;;
		-*)
			cluster=${arg#-}
			while [ -n "$cluster" ]; do
				c=${cluster:0:1}
				cluster=${cluster:1}
				case $c in
				q | D | h) ;;
				f | t | o | m | c)
					if [ -z "$cluster" ] && [ $# -gt 0 ]; then shift; fi
					break
					;;
				*) die "cannot parse $arg for docker build." ;;
				esac
			done
			;;
		*) operands+=("$arg") ;;
		esac
	done
	for arg in "${operands[@]}"; do
		[ "$arg" = - ] || check_ctx "build context" "$arg"
	done
}

check_save() {
	reset_scan
	out_opts=([--output]=out_file)
	short_opts=([o]=out_file)
	scan "$@"
}

# docker run, create and exec: the cidfile is written, env and label files
# and a seccomp profile are read.
check_runlike() {
	reset_scan
	out_opts=([--cidfile]=out_file [--env-file]=in_file [--label-file]=in_file [--security-opt]=sec_opt)
	scan "$@"
}

check_load() {
	reset_scan
	out_opts=([--input]=in_file)
	short_opts=([i]=in_file)
	bools=qh
	scan "$@"
}

# docker import FILE|URL|- [REPOSITORY[:TAG]]
check_import() {
	local arg operands=()
	while [ $# -gt 0 ]; do
		arg=$1
		shift
		case $arg in
		-c | -m | --change | --message | --platform)
			if [ $# -gt 0 ]; then shift; fi
			;;
		-c?* | -m?* | --change=* | --message=* | --platform=* | -h | --help) ;;
		--)
			operands+=("$@")
			break
			;;
		-) operands+=(-) ;;
		-*) die "cannot parse $arg for docker import." ;;
		*) operands+=("$arg") ;;
		esac
	done
	[ ${#operands[@]} -gt 0 ] || return 0
	case ${operands[0]} in
	- | http://* | https://*) ;;
	*) check_src import "${operands[0]}" ;;
	esac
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
	if is_container "$dest"; then
		# Into a container: a local source is read and sent to the daemon.
		if [ "$src" != - ] && ! is_container "$src"; then
			check_src "$who cp" "$src"
		fi
		return 0
	fi
	if [ "$dest" = - ]; then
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

# docker compose: check_compose and the project check.
[ -r "$compose_check" ] || die "$compose_check is missing; the agents' image is broken."
# shellcheck source=docker-compose-check.sh
. "$compose_check"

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
		short_opts=([o]=out_file)
		scan "$@"
		;;
	*) die "docker $cmd $sub is not allowed: builds go to docker-gate's daemon on the default builder (build, ls, du, prune, version, imagetools, inspect, history pass)." ;;
	esac
}

# check ARGS: global options, then the command.
check() {
	local cmd sub globals=
	# Global options come before the command. Only those that cannot change
	# the daemon are let through; everything else (-H, --host, -c,
	# --context, --config, the TLS options, combined short flags such as
	# -DH) is refused.
	while [ $# -gt 0 ]; do
		case $1 in
		-D | --debug | -v | --version | -h | --help | --log-level=*) globals=1 ;;
		-l | --log-level)
			[ $# -gt 1 ] || die "$1 needs a value."
			globals=1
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
	run | create | exec) check_runlike "$@" ;;
	load) check_load "$@" ;;
	import) check_import "$@" ;;
	compose)
		# Claude asks before every command that starts with "docker compose"
		# (managed-settings.json); with an option in between it would not.
		[ -z "$globals" ] || die "write docker compose ... with no option before compose, so that Claude asks the user first."
		check_compose "$@"
		;;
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
		container/run | container/create | container/exec) check_runlike "$@" ;;
		image/build) check_build "$@" ;;
		image/load) check_load "$@" ;;
		image/import) check_import "$@" ;;
		esac
		;;
	esac
}

# buildx keeps its builders under BUILDX_CONFIG and reads a builder file named
# "default" there before the daemon's own builder. A folder made for this call
# alone holds none, whatever was written before. Set before the checks: the
# compose check runs the real CLI too.
buildx_state=$(mktemp -d /tmp/docker-agent-buildx.XXXXXXXX)
trap 'rm -rf -- "$buildx_state"' EXIT
export DOCKER_CONFIG=$config BUILDX_CONFIG=$buildx_state BUILDX_BUILDER=default

check "$@"

status=0
"$real" "$@" || status=$?
exit "$status"
