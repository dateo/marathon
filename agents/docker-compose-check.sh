# shellcheck shell=bash
# The docker compose part of the agents' docker command (docker-wrapper.sh),
# installed as /usr/local/lib/docker-agent/compose-check.sh and sourced by it:
# it uses the wrapper's die, check_src, check_out, check_cp, check_save, scan,
# in_file, no_builder, no_ssh and $real.

# docker compose. Compose runs a service's provider.type as a local program
# and reads build contexts, Dockerfiles, secrets, env and label files from
# local paths, all named in compose files this wrapper does not parse; even
# docker compose config reads env files and prints them. So before every
# subcommand but ls and version the wrapper finds the compose files compose
# will load (compose_files), refuses include: and extends: file: in them, and
# resolves the project with the real CLI (compose_project). Compose files,
# env files and the project folder named on the command line follow the rule
# for local sources. Compose files come only from -f or the default names:
# COMPOSE_FILE and the other COMPOSE_* settings, from the environment or an
# env file, are not supported for the agents.
compose_globals=()
compose_stdin=
compose_named=
compose_remote=
compose_dir=
compose_files=()
compose_envs=()
compose_pending=()
compose_first=

# compose_file WHAT VALUE: a compose file is "-" (stdin), remote (oci://,
# git URLs) or a file in the repositories.
compose_file() {
	compose_named=1
	case $2 in
	-) compose_stdin=1 ;;
	*://*) compose_remote=1 ;;
	*)
		check_src "$1" "$2"
		[ -f "$2" ] || die "$1 $2: no such compose file."
		compose_first=${compose_first:-$2}
		compose_files+=("$(realpath -m -- "$2")")
		;;
	esac
}

# compose_env_file WHAT PATH: an env file compose reads (also for COMPOSE_*).
compose_env_file() {
	check_src "$1" "$2"
	compose_envs+=("$(realpath -m -- "$2")")
}

# compose_env: COMPOSE_FILE, COMPOSE_ENV_FILES, COMPOSE_PATH_SEPARATOR and
# COMPOSE_PROJECT_DIRECTORY would pick compose and env files this wrapper
# would have to follow; they are not supported, -f and --env-file are.
compose_env() {
	local var
	for var in COMPOSE_FILE COMPOSE_ENV_FILES COMPOSE_PATH_SEPARATOR COMPOSE_PROJECT_DIRECTORY COMPOSE_BAKE; do
		[ -z "${!var+set}" ] || die "$var is set; COMPOSE_* settings are not supported for the agents' docker compose: unset it and use -f, --env-file or --project-directory."
	done
}

# compose_dotenv FILE: compose also takes COMPOSE_* settings from the env
# files it reads, in more forms than this wrapper should parse (KEY: value,
# export, quotes). An env file that mentions COMPOSE_ anywhere is refused.
compose_dotenv() {
	local file=$1
	[ -e "$file" ] || return 0
	# A FIFO or device could answer this check one way and compose another.
	[ -f "$file" ] || die "docker compose: $file is not a regular file."
	if LC_ALL=C grep -qaP '\x00' "$file"; then
		die "docker compose: $file is not UTF-8 text."
	fi
	if LC_ALL=C grep -qai 'compose_' "$file"; then
		die "docker compose: $file mentions COMPOSE_; COMPOSE_* settings in env files are not supported for the agents (use -f)."
	fi
}

# compose_found: the env files and compose files compose will load. Every
# .env it may read (the project folder's, the current folder's, the first
# compose file's folder's) must be a local source too, and none may set
# COMPOSE_*. Without -f compose reads compose.yaml (or compose.yml,
# docker-compose.y*ml, and the override files beside it) from the project
# folder or the nearest folder above it.
compose_found() {
	local dir name env
	if [ -z "$compose_named" ]; then
		compose_default
	fi
	local dirs=("${compose_dir:-$PWD}" "$PWD")
	# The first compose file's folder, as compose sees it (the path as
	# given) and where its symlink leads.
	[ -z "$compose_first" ] || dirs+=("$(dirname -- "$(realpath -ms -- "$compose_first")")")
	[ ${#compose_files[@]} -eq 0 ] || dirs+=("$(dirname -- "${compose_files[0]}")")
	for dir in "${dirs[@]}"; do
		if [ -e "$dir/.env" ]; then
			compose_env_file "docker compose (the .env it would read)" "$dir/.env"
		fi
	done
	for env in "${compose_envs[@]}"; do
		compose_dotenv "$env"
	done
}

compose_default() {
	local dir name
	dir=$(realpath -m -- "${compose_dir:-$PWD}")
	while :; do
		for name in compose.yaml compose.yml docker-compose.yaml docker-compose.yml; do
			if [ -e "$dir/$name" ]; then
				for name in compose.yaml compose.yml docker-compose.yaml docker-compose.yml \
					compose.override.yaml compose.override.yml docker-compose.override.yaml docker-compose.override.yml; do
					if [ -e "$dir/$name" ]; then
						check_src "docker compose (the compose file it would read)" "$dir/$name"
						compose_files+=("$dir/$name")
					fi
				done
				return 0
			fi
		done
		[ "$dir" != / ] || return 0
		dir=$(dirname -- "$dir")
	done
}

# compose_scan: include: and extends: file: load more compose files and env
# files that docker compose config does not show, so a project that uses
# them is refused (fail closed: the words anywhere, with file for extends).
# YAML escapes and line continuations could spell them otherwise, and UTF-16
# hides them from grep, so those are refused too.
compose_scan() {
	local f word='(^|[^A-Za-z0-9_-])%s([^A-Za-z0-9_-]|$)' why='include: and extends: with file: are not supported for the agents'
	[ -z "$compose_remote" ] || die "docker compose: a remote compose file cannot be checked; $why, and so this docker command needs local compose files."
	for f in "${compose_files[@]}"; do
		[ -e "$f" ] || die "docker compose: $f: no such compose file."
		[ -f "$f" ] && [ -r "$f" ] || die "docker compose: cannot read $f."
		if LC_ALL=C grep -qaP '\x00' "$f"; then
			die "docker compose: $f is not UTF-8 text."
		fi
		if LC_ALL=C grep -qaE "$(printf "$word" include)" "$f"; then
			die "docker compose: $f uses include ($why)."
		fi
		if LC_ALL=C grep -qaE "$(printf "$word" extends)" "$f" && LC_ALL=C grep -qaE "$(printf "$word" file)" "$f"; then
			die "docker compose: $f uses extends with file ($why)."
		fi
		if LC_ALL=C grep -qaP '\\[xuU]|\\\r?$' "$f"; then
			die "docker compose: $f has \\x, \\u, \\U escapes or a line ending in \\, which this docker command does not read."
		fi
	done
}

# compose_project resolves the project as the subcommand will see it (the
# same global options, every profile, this wrapper's pinned environment) and
# refuses what compose_jq below reports. The uninterpolated project comes
# first: it names the env and label files without reading them, and its
# errors are not shown (they could quote a file). Only once those passed
# does the interpolated run read them.
compose_project() {
	local mode json out kind what path
	[ -z "$compose_stdin" ] || die "docker compose -f - (stdin) would be read by this docker command's check, not by the command; write the file into the repository."
	compose_scan
	for mode in raw full; do
		if [ "$mode" = raw ]; then
			json=$("$real" compose "${compose_globals[@]}" --profile '*' config --format json --no-interpolate 2>/dev/null) ||
				die "the compose project could not be resolved (docker compose config --no-interpolate failed; run it yourself to see why), so this docker command does not run it."
		else
			json=$("$real" compose "${compose_globals[@]}" --profile '*' config --format json) ||
				die "the compose project could not be resolved (docker compose config failed), so this docker command does not run it."
		fi
		out=$(jq -r --arg mode "$mode" "$compose_jq" <<<"$json") ||
			die "the compose project could not be read, so this docker command does not run it."
		while IFS=$'\t' read -r kind what path; do
			case $kind in
			"") ;;
			refuse) die "docker compose: $what" ;;
			src) check_src "docker compose: $what" "$path" ;;
			*) die "docker compose: cannot read the project check's result." ;;
			esac
		done <<<"$out"
	done
}

# check_compose parses the global options first and checks the files they
# name only once it knows the subcommand: ls and version load no project.
check_compose() {
	local arg sub= value i
	while [ $# -gt 0 ]; do
		arg=$1
		case $arg in
		-f | --file | -p | --project-name | --project-directory | --env-file | --profile | --ansi | --progress | --parallel)
			[ $# -gt 1 ] || die "$arg needs a value."
			case $arg in
			-f | --file | --project-directory | --env-file) compose_pending+=("$arg" "$2") ;;
			esac
			compose_globals+=("$arg" "$2")
			shift 2
			continue
			;;
		--file=*) compose_pending+=(--file "${arg#*=}") ;;
		-f?*)
			value=${arg#-f}
			compose_pending+=(-f "${value#=}")
			;;
		--project-directory=* | --env-file=*) compose_pending+=("${arg%%=*}" "${arg#*=}") ;;
		--project-name=* | --profile=* | --ansi=* | --progress=* | --parallel=* | -p?*) ;;
		--all-resources | --compatibility | --dry-run) ;;
		-h | --help)
			shift
			continue
			;;
		-*) die "the compose option $arg is not known to this docker command." ;;
		*)
			sub=$arg
			shift
			break
			;;
		esac
		compose_globals+=("$arg")
		shift
	done
	[ -n "$sub" ] || return 0
	case $sub in
	ls | version) return 0 ;;
	esac
	compose_env
	for ((i = 0; i < ${#compose_pending[@]}; i += 2)); do
		[ "${compose_pending[i]}" != --project-directory ] || compose_dir=${compose_pending[i + 1]}
	done
	for ((i = 0; i < ${#compose_pending[@]}; i += 2)); do
		arg=${compose_pending[i]} value=${compose_pending[i + 1]}
		case $arg in
		--project-directory) check_src "$arg" "$value" ;;
		--env-file) compose_env_file "$arg" "$value" ;;
		*)
			# Which folder a relative -f is read from with another project
			# folder is not something this wrapper should guess.
			if [ -n "$compose_dir" ] && [[ $value != /* && $value != *://* && $value != - ]] &&
				[ "$(realpath -m -- "$compose_dir")" != "$(realpath -m -- .)" ]; then
				die "$arg $value: with --project-directory, name the compose file by its absolute path."
			fi
			compose_file "$arg" "$value"
			;;
		esac
	done
	compose_found
	case $sub in
	attach | build | commit | config | convert | cp | create | down | events | exec | export | images | kill | logs | pause | port | ps | publish | pull | push | restart | rm | run | scale | start | stats | stop | top | unpause | up | volumes | wait) ;;
	watch) die "docker compose watch is not allowed: it copies and syncs local files outside docker-gate." ;;
	*) die "docker compose $sub is not known to this docker command." ;;
	esac
	case $sub in
	build | up)
		for arg in "$@"; do
			case $arg in
			--builder | --builder=*) no_builder --builder ;;
			--ssh | --ssh=*) no_ssh "docker compose $sub $arg" ;;
			--watch | --watch=* | -w* | -[!-]*w*) die "docker compose $sub --watch is not allowed: it copies and syncs local files outside docker-gate." ;;
			esac
		done
		;;
	run)
		reset_scan
		out_opts=([--env-from-file]=in_file)
		scan "$@"
		;;
	cp) check_cp compose "$@" ;;
	config | convert)
		reset_scan
		out_opts=([--output]=out_file)
		short_opts=([o]=out_file)
		bools=q
		scan "$@"
		;;
	export) check_save "$@" ;;
	esac
	compose_project
}

# compose_jq reads the project compose config printed and prints one line
# per finding: "refuse<TAB>why" or "src<TAB>what<TAB>local path" (checked
# with check_src). --arg mode: "full" for the interpolated project, "raw" for
# the uninterpolated one, where only the env and label files are read (and a
# variable in their paths is refused). Everything it cannot read is refused.
# jq 1.6 (the image's).
compose_jq=$(
	cat <<'JQ'
def clean: tostring | gsub("[\u0000-\u001f]"; "?");
def path(what):
  if type != "string" then "refuse\t\(what): cannot parse \(tojson | clean)."
  elif test("[\u0000-\u001f]") then "refuse\t\(what): a path with control characters is not allowed."
  elif startswith("/") then "src\t\(what)\t\(.)"
  else "refuse\t\(what) \(clean): not an absolute path, so it cannot be checked." end;
def remote: type == "string" and test("^(https?|git|ssh)://|^git@");
def context(what; named):
  if remote then empty
  elif named and type == "string" and test("^(docker-image://|service:|target:)") then empty
  elif type == "string" and test("^[A-Za-z][A-Za-z0-9+.-]*://") then
    "refuse\t\(what) \(clean): this kind of context is not allowed (only URLs and folders in the repositories)."
  else path(what) end;
def filepath(what):
  if type == "string" and test("\\$") then "refuse\t\(what) \(clean): a variable in the path is not allowed here."
  else path(what) end;
def items: if type == "array" then .[] elif . == null then empty else . end;
def models:
  if (.models // {}) != {} then "refuse\tmodels: Compose runs the model runner as a local program; not allowed." else empty end;

if $mode == "raw" then
  models,
  (.services // {} | to_entries[] | .key as $s | .value
   | (if .provider != null then "refuse\tservice \($s | clean): provider runs a local program outside docker-gate; not allowed." else empty end),
     models,
     (.env_file | items | (if type == "object" then .path else . end) | filepath("service \($s | clean) env_file")),
     (.label_file | items | filepath("service \($s | clean) label_file")))
else
  models,
  (["secrets", "configs"][] as $k | (.[$k] // {}) | to_entries[] | .key as $n | .value
   | (if .environment != null then "refuse\t\($k) \($n | clean): environment: hands the container the docker command's environment variable; not allowed." else empty end),
     (if .file != null then .file | path("\($k) \($n | clean) file") else empty end)),
  (.services // {} | to_entries[] | .key as $s | .value | "service \($s | clean)" as $w
   | (if .provider != null then "refuse\t\($w): provider runs a local program outside docker-gate; not allowed." else empty end),
     models,
     (if .build == null then empty
      elif (.build | type) != "object" then "refuse\t\($w): cannot parse build."
      else .build
      | (if .ssh != null then "refuse\t\($w): build.ssh hands the build the agent's SSH keys or agent; not allowed." else empty end),
        (.context as $c
         | ($c | context("\($w) build.context"; false)),
           (if .dockerfile != null and ($c | type) == "string" and ($c | remote | not) then
              .dockerfile | (if type == "string" and (startswith("/") | not) then "\($c)/\(.)" else . end)
              | path("\($w) build.dockerfile")
            else empty end)),
        (.additional_contexts // {} | to_entries[] | .key as $k | .value
         | context("\($w) build.additional_contexts.\($k | clean)"; true)),
        (.cache_to | items | clean
         | if test("dest\\s*=|type\\s*=\\s*local"; "i") then "refuse\t\($w): build.cache_to \(.) writes a local cache; use a registry cache." else empty end),
        (.cache_from | items | clean
         | if test("\"") then "refuse\t\($w): build.cache_from \(.): quotes are not allowed here."
           else split(",")[] | select(test("^\\s*src\\s*="; "i")) | sub("^\\s*src\\s*="; ""; "i")
           | path("\($w) build.cache_from") end)
      end))
end
JQ
)
