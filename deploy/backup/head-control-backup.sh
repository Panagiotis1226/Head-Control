#!/usr/bin/env bash
# head-control-backup.sh — back up and restore a whole headscale + Head-Control
# installation: headscale's database, keys and config, Head-Control's data, the
# compose file and its .env.
#
# Why a script on the host and not a button in the UI: the machines and keys of
# a tailnet live in headscale's own files. Only a copy of those files brings a
# tailnet back with its machines still registered and its keys still valid.
#
#   sudo ./head-control-backup.sh backup  --out /root/backups
#   sudo ./head-control-backup.sh list    ARCHIVE
#   sudo ./head-control-backup.sh restore ARCHIVE
#
# See docs/backup.md, or run it with --help.

set -euo pipefail

SCRIPT_VERSION=1
PROG=$(basename "$0")
TAB=$'\t'
US=$'\x1f' # separates fields that may be empty (docker's answers)

usage() {
  cat <<EOF
$PROG — back up and restore headscale + Head-Control

Usage:
  $PROG backup  [options]            make an archive
  $PROG list    ARCHIVE [options]    show what an archive holds
  $PROG restore ARCHIVE [options]    put an archive back

What is backed up
  headscale      everything the service keeps on disk (database, private keys,
                 config, policy file, DNS records)
  head-control   its data directory (history, audit log, labels)
  compose        the compose file(s) and .env of containers started by compose
  extra          other containers named with --container, and anything
                 named with --include

Where the two services are (default: found automatically — a container is
recognised by its image, whatever it is called; else a unit "headscale")
  --headscale-container NAME     the container headscale runs in
  --head-control-container NAME  the container Head-Control runs in
  --container NAME         another container to take along, for example a
                           reverse proxy: its volumes, mounted files and
                           compose file. Repeatable. It is copied while it
                           runs, and restarted after a restore.

  --headscale SPEC         docker:NAME | systemd:UNIT | cmd | none
  --headscale-path PATH    a file or directory of headscale; repeatable.
                           For systemd and cmd the default is /etc/headscale
                           and /var/lib/headscale. Docker: every mount.
  --headscale-stop-cmd C   with "cmd": how to stop headscale
  --headscale-start-cmd C  with "cmd": how to start it again
  --head-control SPEC      docker:NAME | systemd:UNIT | cmd | none
  --head-control-path PATH, --head-control-stop-cmd C, --head-control-start-cmd C
  --include PATH           another file or directory to add; repeatable

Backup
  --out DIR                where the archive is written (default: .)
  --no-stop                copy while the services run (the default stops them
                           for the few seconds the copy takes, so the databases
                           are consistent)
  --database-external      headscale uses PostgreSQL and you dump it yourself
                           (add the dump with --include)

Encryption (an archive holds headscale's private key and your API key)
  --passphrase-file FILE   read the passphrase from the first line of FILE
                           (or set HEAD_CONTROL_BACKUP_PASSPHRASE); otherwise
                           the script asks
  --no-encrypt             write, or read, a plain .tar.gz

Restore
  --only NAME              restore one part: headscale | head-control |
                           compose | extra; repeatable
  --no-start               leave the services stopped afterwards
  --yes                    do not ask before overwriting

What is on disk before a restore is not deleted: each file or directory is
moved aside as NAME.before-restore-<time>, and listed at the end.
EOF
}

say() { printf '%s\n' "$*"; }
warn() { printf '%s: warning: %s\n' "$PROG" "$*" >&2; }
die() {
  printf '%s: %s\n' "$PROG" "$*" >&2
  exit 1
}

# ---- options ---------------------------------------------------------------

CMD=""
ARCHIVE=""
OUT_DIR="."
HS_SPEC="auto"
HC_SPEC="auto"
HS_PATHS=()
HC_PATHS=()
HS_STOP_CMD=""
HS_START_CMD=""
HC_STOP_CMD=""
HC_START_CMD=""
INCLUDES=()
EXTRA_CONTAINERS=()
NO_STOP=0
NO_START=0
NO_ENCRYPT=0
ASSUME_YES=0
DB_EXTERNAL=0
PASSPHRASE_FILE=""
ONLY=()

need_arg() { [ $# -ge 2 ] || die "$1 needs a value"; }

parse_args() {
  [ $# -ge 1 ] || {
    usage
    exit 1
  }
  case "$1" in
    backup | restore | list) CMD=$1 ;;
    -h | --help | help)
      usage
      exit 0
      ;;
    *) die "unknown command \"$1\" (backup, restore or list; --help explains)" ;;
  esac
  shift
  while [ $# -gt 0 ]; do
    case "$1" in
      --out) need_arg "$@"; OUT_DIR=$2; shift 2 ;;
      --headscale) need_arg "$@"; HS_SPEC=$2; shift 2 ;;
      --head-control) need_arg "$@"; HC_SPEC=$2; shift 2 ;;
      --headscale-container) need_arg "$@"; HS_SPEC="docker:$2"; shift 2 ;;
      --head-control-container) need_arg "$@"; HC_SPEC="docker:$2"; shift 2 ;;
      --container) need_arg "$@"; EXTRA_CONTAINERS+=("$2"); shift 2 ;;
      --headscale-path) need_arg "$@"; HS_PATHS+=("$2"); shift 2 ;;
      --head-control-path) need_arg "$@"; HC_PATHS+=("$2"); shift 2 ;;
      --headscale-stop-cmd) need_arg "$@"; HS_STOP_CMD=$2; shift 2 ;;
      --headscale-start-cmd) need_arg "$@"; HS_START_CMD=$2; shift 2 ;;
      --head-control-stop-cmd) need_arg "$@"; HC_STOP_CMD=$2; shift 2 ;;
      --head-control-start-cmd) need_arg "$@"; HC_START_CMD=$2; shift 2 ;;
      --include) need_arg "$@"; INCLUDES+=("$2"); shift 2 ;;
      --passphrase-file) need_arg "$@"; PASSPHRASE_FILE=$2; shift 2 ;;
      --only) need_arg "$@"; ONLY+=("$2"); shift 2 ;;
      --no-stop) NO_STOP=1; shift ;;
      --no-start) NO_START=1; shift ;;
      --no-encrypt) NO_ENCRYPT=1; shift ;;
      --database-external) DB_EXTERNAL=1; shift ;;
      --yes | -y) ASSUME_YES=1; shift ;;
      -h | --help)
        usage
        exit 0
        ;;
      -*) die "unknown option $1 (--help lists them)" ;;
      *)
        [ -z "$ARCHIVE" ] || die "unexpected argument \"$1\""
        ARCHIVE=$1
        shift
        ;;
    esac
  done
  case "$CMD" in
    backup) [ -z "$ARCHIVE" ] || die "backup takes no archive name; use --out DIR" ;;
    *) [ -n "$ARCHIVE" ] || die "$CMD needs the archive: $PROG $CMD ARCHIVE" ;;
  esac
  local o
  for o in ${ONLY[@]+"${ONLY[@]}"}; do
    case "$o" in
      headscale | head-control | compose | extra) ;;
      *) die "--only takes headscale, head-control, compose or extra, not \"$o\"" ;;
    esac
  done
}

# ---- small helpers ---------------------------------------------------------

have() { command -v "$1" >/dev/null 2>&1; }

DOCKER=${HEAD_CONTROL_BACKUP_DOCKER:-docker}

docker_ok() { have "$DOCKER" && "$DOCKER" version >/dev/null 2>&1; }

container_exists() { "$DOCKER" inspect --type container "$1" >/dev/null 2>&1; }

container_running() {
  [ "$("$DOCKER" inspect --type container --format '{{.State.Running}}' "$1" 2>/dev/null)" = "true" ]
}

unit_exists() { have systemctl && systemctl cat "$1" >/dev/null 2>&1; }

all_containers() { "$DOCKER" ps -a --format '{{.Names}}' 2>/dev/null || true; }

# The containers that run COMP (headscale or head-control), whatever they are
# called: those whose image is named COMP, or that compose started as its
# service COMP. One name per line.
container_candidates() { # comp
  local comp=$1 name image service
  while IFS= read -r name; do
    [ -n "$name" ] || continue
    image=$("$DOCKER" inspect --type container --format '{{.Config.Image}}' "$name" 2>/dev/null || true)
    service=$("$DOCKER" inspect --type container --format \
      '{{index .Config.Labels "com.docker.compose.service"}}' "$name" 2>/dev/null || true)
    # registry.example:5000/owner/name:tag@digest -> name
    image=${image%%@*}
    image=${image##*/}
    image=${image%%:*}
    if [ "$image" = "$comp" ] || [ "$service" = "$comp" ]; then
      printf '%s\n' "$name"
    fi
  done < <(all_containers)
}

# Which container runs COMP: the one with the usual name, else the only one
# that looks like it. Several candidates: ask, or stop and say how to choose.
# Prints the name, or nothing when there is none.
find_container() { # comp usual-name
  local comp=$1 usual=$2 cands=() c
  if container_exists "$usual"; then
    printf '%s' "$usual"
    return 0
  fi
  while IFS= read -r c; do
    [ -z "$c" ] || cands+=("$c")
  done < <(container_candidates "$comp")
  case ${#cands[@]} in
    0) return 0 ;;
    1)
      printf '%s' "${cands[0]}"
      return 0
      ;;
  esac
  if [ -t 0 ] && [ -t 2 ]; then
    local answer
    printf 'Several containers look like %s:\n' "$comp" >&2
    printf '  %s\n' "${cands[@]}" >&2
    read -r -p "Which one? " answer
    for c in "${cands[@]}"; do
      if [ "$c" = "$answer" ]; then
        printf '%s' "$c"
        return 0
      fi
    done
    die "\"$answer\" is not one of them"
  fi
  die "several containers look like $comp (${cands[*]}); name one with --$comp-container NAME"
}

# A path must fit on one line of the manifest.
check_path_chars() {
  case "$1" in
    *"$TAB"* | *$'\n'*) die "a path with a tab or a line break cannot be backed up: $1" ;;
  esac
  case "$1" in
    /*) ;;
    *) die "paths must be absolute: $1" ;;
  esac
}

WORK=""
STOPPED=()   # every component this run stopped and has not started again
RESTORING=0  # 1 once a restore has begun to change files
MOVED=()     # what a restore moved aside
cleanup() {
  local code=$?
  trap - EXIT INT TERM
  if [ ${#STOPPED[@]} -gt 0 ]; then
    if [ "$RESTORING" -eq 1 ]; then
      # Half-restored files: starting the services on them could make things
      # worse (headscale would create a new, empty database).
      warn "the restore did not finish. Left stopped: ${STOPPED[*]}"
      if [ ${#MOVED[@]} -gt 0 ]; then
        warn "what was there before is in:"
        local m
        for m in "${MOVED[@]}"; do warn "  $m"; done
        warn "to go back, remove the half-restored path and rename that one to its old name"
      fi
    elif [ "$NO_START" -eq 0 ]; then
      # A backup must never leave a service down that was running before.
      local c
      for c in "${STOPPED[@]}"; do
        warn "starting $c again after an interrupted run"
        start_component "$c" || warn "could not start $c — start it by hand"
      done
    fi
  fi
  if [ -n "$WORK" ] && [ -d "$WORK" ]; then
    if [ -d "$WORK/gnupg" ] && have gpgconf; then
      gpgconf --homedir "$WORK/gnupg" --kill gpg-agent >/dev/null 2>&1 || true
    fi
    rm -rf "$WORK"
  fi
  exit "$code"
}

make_workdir() {
  local base=$1
  WORK=$(mktemp -d "$base/.head-control-backup.XXXXXXXX") || die "cannot create a working directory in $base"
  chmod 700 "$WORK"
}

# ---- components ------------------------------------------------------------
# A component is headscale or head-control: how it runs (KIND, TARGET) and the
# paths it keeps its state in.

declare -A KIND TARGET STOP_CMD START_CMD
COMPONENTS=()

# Lines of the manifest, built during a backup.
MANIFEST_LINES=()
# Paths to archive: parallel arrays.
P_COMPONENT=()
P_TYPE=() # bind | volume | path
P_SOURCE=()
P_VOLUME=()
declare -A SEEN_SOURCE

add_path() { # component type source [volume]
  local comp=$1 type=$2 src=$3 vol=${4:-}
  src=${src%/}
  [ -n "$src" ] || src=/
  check_path_chars "$src"
  if [ -n "${SEEN_SOURCE[$src]:-}" ]; then
    return 0 # one copy is enough when two services mount the same thing
  fi
  if [ ! -e "$src" ]; then
    warn "$comp: $src does not exist; left out"
    return 0
  fi
  if [ ! -f "$src" ] && [ ! -d "$src" ]; then
    return 0 # sockets, devices
  fi
  SEEN_SOURCE[$src]=1
  P_COMPONENT+=("$comp")
  P_TYPE+=("$type")
  P_SOURCE+=("$src")
  P_VOLUME+=("$vol")
}

# Mounts that are the host's, not the service's.
skip_mount() {
  case "$1" in
    /var/run/docker.sock | /run/docker.sock | /etc/localtime | /etc/timezone | /etc/hosts | /etc/resolv.conf | /etc/hostname) return 0 ;;
    /proc | /proc/* | /sys | /sys/* | /dev | /dev/*) return 0 ;;
  esac
  return 1
}

docker_component_paths() { # component container
  local comp=$1 name=$2 type vol src
  while IFS=$US read -r type vol src; do
    [ -n "$type" ] || continue
    skip_mount "$src" && continue
    case "$type" in
      bind) add_path "$comp" bind "$src" ;;
      volume) add_path "$comp" volume "$src" "$vol" ;;
    esac
  done < <("$DOCKER" inspect --type container --format \
    '{{range .Mounts}}{{.Type}}{{"\x1f"}}{{.Name}}{{"\x1f"}}{{.Source}}{{"\n"}}{{end}}' "$name")

  # The labels compose puts on a volume; a restore on a new machine creates the
  # volume with them, so compose takes it as its own.
  local i
  for i in "${!P_SOURCE[@]}"; do
    if [ "${P_COMPONENT[$i]}" != "$comp" ] || [ "${P_TYPE[$i]}" != volume ]; then continue; fi
    local k v
    # shellcheck disable=SC2016 # $k and $v below belong to docker's template
    while IFS=$US read -r k v; do
      case "$k" in
        com.docker.compose.project | com.docker.compose.volume | com.docker.compose.version)
          [ -z "$v" ] || MANIFEST_LINES+=("vlabel${TAB}${P_VOLUME[$i]}${TAB}$k${TAB}$v")
          ;;
      esac
    done < <("$DOCKER" volume inspect --format \
      '{{range $k, $v := .Labels}}{{$k}}{{"\x1f"}}{{$v}}{{"\n"}}{{end}}' "${P_VOLUME[$i]}" 2>/dev/null || true)
  done

  # Started by compose? Then its compose file(s) and .env belong in the backup.
  local dir files label f list
  dir=$("$DOCKER" inspect --type container --format \
    '{{index .Config.Labels "com.docker.compose.project.working_dir"}}' "$name" 2>/dev/null || true)
  for label in com.docker.compose.project.config_files com.docker.compose.project.environment_file; do
    files=$("$DOCKER" inspect --type container --format \
      "{{index .Config.Labels \"$label\"}}" "$name" 2>/dev/null || true)
    if [ -z "$files" ] || [ "$files" = "<no value>" ]; then continue; fi
    IFS=, read -r -a list <<<"$files"
    for f in ${list[@]+"${list[@]}"}; do
      case "$f" in /*) [ -f "$f" ] && add_path compose path "$f" ;; esac
    done
  done
  if [ -n "$dir" ] && [ "$dir" != "<no value>" ] && [ -d "$dir" ]; then
    for f in "$dir/.env" "$dir/docker-compose.override.yaml" "$dir/docker-compose.override.yml" \
      "$dir/compose.override.yaml" "$dir/compose.override.yml"; do
      [ -f "$f" ] && add_path compose path "$f"
    done
    MANIFEST_LINES+=("composedir${TAB}$comp${TAB}$dir")
  fi

  local image
  image=$("$DOCKER" inspect --type container --format '{{.Config.Image}}' "$name" 2>/dev/null || true)
  if [ "$comp" = extra ]; then
    MANIFEST_LINES+=("container${TAB}$name${TAB}${image:--}")
  elif [ -n "$image" ]; then
    MANIFEST_LINES+=("image${TAB}$comp${TAB}$image")
  fi
}

# Paths named in a natively installed headscale's config that lie outside the
# directories already taken (a database or key kept somewhere else).
native_config_paths() { # component config-file
  local comp=$1 cfg=$2 p covered i
  [ -f "$cfg" ] || return 0
  while IFS= read -r p; do
    [ -e "$p" ] || continue
    covered=0
    for i in "${!P_SOURCE[@]}"; do
      case "$p" in
        "${P_SOURCE[$i]}" | "${P_SOURCE[$i]}"/*) covered=1 ;;
      esac
    done
    if [ "$covered" -eq 0 ]; then
      say "  also taking $p (named in $cfg)"
      add_path "$comp" path "$p"
    fi
  done < <(sed -n -E 's/^[[:space:]]*[A-Za-z0-9_]*(path|dir)[[:space:]]*:[[:space:]]*"?(\/[^"#[:space:]]+)"?.*$/\2/p' "$cfg" | sort -u)
}

uses_postgres() { # any of the headscale config files found
  local i f
  for i in "${!P_SOURCE[@]}"; do
    [ "${P_COMPONENT[$i]}" = headscale ] || continue
    for f in "${P_SOURCE[$i]}" "${P_SOURCE[$i]}/config.yaml" "${P_SOURCE[$i]}/config.yml"; do
      [ -f "$f" ] || continue
      case "$f" in *.yaml | *.yml) ;; *) continue ;; esac
      if grep -Eq '^[[:space:]]*type:[[:space:]]*"?postgres' "$f" 2>/dev/null; then
        return 0
      fi
    done
  done
  return 1
}

resolve_component() { # name spec default-container default-unit default-paths...
  local comp=$1 spec=$2 dcontainer=$3 dunit=$4
  shift 4
  local defaults=("$@")
  local upaths_name=HC_PATHS
  [ "$comp" != headscale ] || upaths_name=HS_PATHS
  local -n upaths=$upaths_name

  if [ "$spec" = auto ]; then
    local found=""
    if docker_ok; then
      found=$(find_container "$comp" "$dcontainer")
    fi
    if [ -n "$found" ]; then
      spec="docker:$found"
      [ "$found" = "$dcontainer" ] || say "  $comp: runs in the container \"$found\""
    elif [ -n "$dunit" ] && unit_exists "$dunit"; then
      spec="systemd:$dunit"
    elif [ ${#upaths[@]} -gt 0 ]; then
      spec="paths"
    elif [ ${#defaults[@]} -gt 0 ] && [ -e "${defaults[0]}" ]; then
      spec="paths"
    else
      spec="none"
      say "  $comp: not found on this machine (no container that runs it${dunit:+, no unit \"$dunit\"}); left out"
      say "    if it runs in a container here, name it with --$comp-container NAME"
    fi
  fi

  case "$spec" in
    none) return 0 ;;
    docker:*)
      docker_ok || die "$comp: docker is not available, but --$comp $spec asks for it"
      local name=${spec#docker:}
      container_exists "$name" || die "$comp: there is no container \"$name\""
      KIND[$comp]=docker
      TARGET[$comp]=$name
      docker_component_paths "$comp" "$name"
      ;;
    systemd:*)
      local unit=${spec#systemd:}
      unit_exists "$unit" || die "$comp: there is no systemd unit \"$unit\""
      KIND[$comp]=systemd
      TARGET[$comp]=$unit
      ;;
    cmd)
      KIND[$comp]=cmd
      TARGET[$comp]=-
      ;;
    paths)
      KIND[$comp]=paths
      TARGET[$comp]=-
      warn "$comp: no way to stop it is known, so it is copied while it may be running (use --$comp systemd:UNIT, docker:NAME or cmd)"
      ;;
    *) die "--$comp takes docker:NAME, systemd:UNIT, cmd or none, not \"$spec\"" ;;
  esac
  COMPONENTS+=("$comp")

  local p
  for p in ${upaths[@]+"${upaths[@]}"}; do
    add_path "$comp" path "$p"
  done
  if [ "${KIND[$comp]}" != docker ] && [ ${#upaths[@]} -eq 0 ]; then
    for p in ${defaults[@]+"${defaults[@]}"}; do
      [ -e "$p" ] && add_path "$comp" path "$p"
    done
  fi
  if [ "$comp" = headscale ] && [ "${KIND[$comp]}" != docker ]; then
    local i
    for i in "${!P_SOURCE[@]}"; do
      [ "${P_COMPONENT[$i]}" = headscale ] || continue
      native_config_paths headscale "${P_SOURCE[$i]}/config.yaml"
      native_config_paths headscale "${P_SOURCE[$i]}/config.yml"
      case "${P_SOURCE[$i]}" in *.yaml | *.yml) native_config_paths headscale "${P_SOURCE[$i]}" ;; esac
    done
  fi

  local n=0 i
  for i in "${!P_SOURCE[@]}"; do
    [ "${P_COMPONENT[$i]}" = "$comp" ] && n=$((n + 1))
  done
  [ "$n" -gt 0 ] || die "$comp: nothing to back up was found (name its files with --$comp-path)"
  MANIFEST_LINES+=("component${TAB}$comp${TAB}${KIND[$comp]}${TAB}${TARGET[$comp]}")
}

component_running() {
  local comp=$1
  case "${KIND[$comp]:-}" in
    docker) container_running "${TARGET[$comp]}" ;;
    systemd) systemctl is-active --quiet "${TARGET[$comp]}" ;;
    cmd) [ -n "${STOP_CMD[$comp]:-}" ] ;;
    *) return 1 ;;
  esac
}

stop_component() {
  local comp=$1
  case "${KIND[$comp]:-}" in
    docker) "$DOCKER" stop "${TARGET[$comp]}" >/dev/null ;;
    systemd) systemctl stop "${TARGET[$comp]}" ;;
    cmd) sh -c "${STOP_CMD[$comp]}" ;;
  esac
}

start_component() {
  local comp=$1
  case "${KIND[$comp]:-}" in
    docker) "$DOCKER" start "${TARGET[$comp]}" >/dev/null ;;
    systemd) systemctl start "${TARGET[$comp]}" ;;
    cmd) [ -z "${START_CMD[$comp]:-}" ] || sh -c "${START_CMD[$comp]}" ;;
  esac
}

stop_all() {
  local comp
  # Head-Control first: it talks to headscale.
  for comp in head-control headscale; do
    [ -n "${KIND[$comp]:-}" ] || continue
    if component_running "$comp"; then
      say "  stopping $comp"
      stop_component "$comp"
      STOPPED+=("$comp")
    fi
  done
}

start_stopped() {
  local comp was s
  # headscale first: Head-Control talks to it.
  for comp in headscale head-control; do
    was=0
    for s in ${STOPPED[@]+"${STOPPED[@]}"}; do [ "$s" = "$comp" ] && was=1; done
    [ "$was" -eq 1 ] || continue
    say "  starting $comp"
    start_component "$comp" || warn "could not start $comp — start it by hand"
  done
  STOPPED=()
}

# ---- passphrase and encryption ---------------------------------------------

PASSPHRASE=""

read_passphrase() { # confirm(0|1)
  local confirm=$1
  if [ -n "$PASSPHRASE_FILE" ]; then
    [ -r "$PASSPHRASE_FILE" ] || die "cannot read the passphrase file $PASSPHRASE_FILE"
    IFS= read -r PASSPHRASE <"$PASSPHRASE_FILE" || true
  elif [ -n "${HEAD_CONTROL_BACKUP_PASSPHRASE:-}" ]; then
    PASSPHRASE=$HEAD_CONTROL_BACKUP_PASSPHRASE
  else
    [ -t 0 ] || die "no passphrase: use --passphrase-file FILE or HEAD_CONTROL_BACKUP_PASSPHRASE (or --no-encrypt for a plain archive)"
    local again
    IFS= read -rs -p "Passphrase for the archive: " PASSPHRASE
    printf '\n'
    if [ "$confirm" -eq 1 ]; then
      IFS= read -rs -p "Once more: " again
      printf '\n'
      [ "$PASSPHRASE" = "$again" ] || die "the two passphrases differ"
    fi
  fi
  [ -n "$PASSPHRASE" ] || die "the passphrase is empty"
  if [ "$confirm" -eq 1 ] && [ ${#PASSPHRASE} -lt 12 ]; then
    warn "that passphrase is short; the archive is only as safe as it is"
  fi
}

gpg_base() {
  mkdir -p "$WORK/gnupg"
  chmod 700 "$WORK/gnupg"
  GPG=(gpg --homedir "$WORK/gnupg" --batch --yes --quiet --no-tty --pinentry-mode loopback --passphrase-fd 3)
}

encrypt_to() { # out-file ; reads the plain archive on stdin
  gpg_base
  "${GPG[@]}" --symmetric --cipher-algo AES256 --s2k-mode 3 --s2k-digest-algo SHA512 \
    --s2k-count 65011712 --compress-algo none -o "$1" 3< <(printf '%s' "$PASSPHRASE")
}

decrypt_from() { # in-file ; writes the plain archive on stdout
  gpg_base
  "${GPG[@]}" --decrypt "$1" 3< <(printf '%s' "$PASSPHRASE")
}

is_encrypted() { # archive
  # A plain archive is gzip: it starts with 1f 8b.
  local magic
  magic=$(head -c 2 "$1" | od -An -tx1 | tr -d ' \n')
  [ "$magic" != "1f8b" ]
}

# ---- backup ----------------------------------------------------------------

do_backup() {
  [ "$(id -u)" -eq 0 ] || [ -n "${HEAD_CONTROL_BACKUP_ALLOW_NON_ROOT:-}" ] ||
    die "run this as root (sudo): the files belong to other users and their owners must be kept"
  have tar || die "tar is not installed"
  [ -d "$OUT_DIR" ] || mkdir -p "$OUT_DIR" || die "cannot create $OUT_DIR"
  OUT_DIR=$(cd "$OUT_DIR" && pwd)
  if [ "$NO_ENCRYPT" -eq 0 ]; then
    have gpg || die "gpg is not installed (install gnupg, or use --no-encrypt for a plain archive)"
  fi

  STOP_CMD[headscale]=$HS_STOP_CMD
  START_CMD[headscale]=$HS_START_CMD
  STOP_CMD[head-control]=$HC_STOP_CMD
  START_CMD[head-control]=$HC_START_CMD

  say "Looking for what to back up"
  resolve_component headscale "$HS_SPEC" headscale headscale /etc/headscale /var/lib/headscale
  resolve_component head-control "$HC_SPEC" head-control ""
  local p c
  for c in ${EXTRA_CONTAINERS[@]+"${EXTRA_CONTAINERS[@]}"}; do
    docker_ok || die "docker is not available, but --container $c asks for it"
    container_exists "$c" || die "there is no container \"$c\" (the containers here: $(all_containers | tr '\n' ' '))"
    if [ "$c" = "${TARGET[headscale]:-}" ] || [ "$c" = "${TARGET[head-control]:-}" ]; then
      continue # already taken as one of the two services
    fi
    docker_component_paths extra "$c"
    say "  also the container \"$c\" (copied while it runs)"
  done
  for p in ${INCLUDES[@]+"${INCLUDES[@]}"}; do
    add_path extra path "$p"
  done
  [ ${#P_SOURCE[@]} -gt 0 ] || die "nothing to back up: neither headscale nor Head-Control was found, and nothing was named with --container or --include"

  if [ -n "${KIND[headscale]:-}" ] && uses_postgres; then
    if [ "$DB_EXTERNAL" -eq 0 ]; then
      die "headscale's config names a PostgreSQL database, which is not in its files. Dump it (pg_dump), add the dump with --include, and pass --database-external"
    fi
    MANIFEST_LINES+=("note${TAB}headscale uses PostgreSQL; its database is only in this archive if a dump was included")
  fi

  local i
  for i in "${!P_SOURCE[@]}"; do
    printf '  %-12s %s%s\n' "${P_COMPONENT[$i]}" "${P_SOURCE[$i]}" \
      "$([ "${P_TYPE[$i]}" = volume ] && printf '  (volume %s)' "${P_VOLUME[$i]}")"
  done

  if [ "$NO_ENCRYPT" -eq 0 ]; then
    read_passphrase 1
  else
    warn "the archive will not be encrypted; it holds headscale's private key and whatever is in .env"
  fi

  make_workdir "$OUT_DIR"
  mkdir "$WORK/stage" "$WORK/stage/paths"

  if [ "$NO_STOP" -eq 0 ]; then
    stop_all
  else
    warn "copying while the services run; a database written to at that moment may need repair after a restore"
  fi

  say "Copying"
  local kind
  for i in "${!P_SOURCE[@]}"; do
    local src=${P_SOURCE[$i]}
    kind="file"
    if [ -d "$src" ]; then kind="dir"; fi
    tar -C "$(dirname "$src")" --numeric-owner -cpf "$WORK/stage/paths/$i.tar" -- "$(basename "$src")"
    MANIFEST_LINES+=("path${TAB}$i${TAB}${P_COMPONENT[$i]}${TAB}${P_TYPE[$i]}${TAB}$kind${TAB}$src${TAB}${P_VOLUME[$i]:--}")
  done

  if [ "$NO_STOP" -eq 0 ]; then
    start_stopped
  fi

  local stamp host
  stamp=$(date -u +%Y%m%d-%H%M%S)
  host=$(hostname 2>/dev/null || echo host)
  host=$(printf '%s' "$host" | tr -c 'A-Za-z0-9._-' '_')
  [ -n "$host" ] || host=host
  {
    printf 'head-control-backup\t%s\n' "$SCRIPT_VERSION"
    printf 'created\t%s\n' "$(date -u +%Y-%m-%dT%H:%M:%SZ)"
    printf 'host\t%s\n' "$host"
    printf 'stopped\t%s\n' "$([ "$NO_STOP" -eq 0 ] && echo yes || echo no)"
    printf '%s\n' "${MANIFEST_LINES[@]}"
  } >"$WORK/stage/manifest.tsv"

  local out="$OUT_DIR/head-control-backup-$host-$stamp.tar.gz"
  if [ "$NO_ENCRYPT" -eq 0 ]; then out="$out.gpg"; fi
  say "Writing the archive"
  local old_umask
  old_umask=$(umask)
  umask 077
  if [ "$NO_ENCRYPT" -eq 0 ]; then
    tar -C "$WORK/stage" -czf - manifest.tsv paths | encrypt_to "$out"
  else
    tar -C "$WORK/stage" -czf "$out" manifest.tsv paths
  fi
  umask "$old_umask"
  [ -s "$out" ] || die "the archive was not written"
  chmod 600 "$out"

  say ""
  say "Backup written: $out ($(du -h "$out" | cut -f1))"
  if [ "$NO_ENCRYPT" -eq 0 ]; then
    say "It is encrypted. Without the passphrase it cannot be restored — keep the passphrase somewhere else than the archive."
  fi
  say "Check it with: $PROG list $out"
}

# ---- reading an archive ----------------------------------------------------

M_CREATED=""
M_HOST=""
M_STOPPED=""
M_NOTES=()
M_COMPONENTS=() # "name<TAB>kind<TAB>target"
M_PATHS=()      # "id<TAB>component<TAB>type<TAB>kind<TAB>source<TAB>volume"
M_VLABELS=()    # "volume<TAB>key<TAB>value"
M_COMPOSEDIRS=()
M_IMAGES=()
M_XCONTAINERS=() # "name<TAB>image": other containers taken along

open_archive() {
  [ -f "$ARCHIVE" ] || die "there is no file $ARCHIVE"
  have tar || die "tar is not installed"
  local dir
  dir=$(cd "$(dirname "$ARCHIVE")" && pwd)
  # Unpack next to the archive if that is writable, else in the temp directory.
  if [ -w "$dir" ]; then make_workdir "$dir"; else make_workdir "${TMPDIR:-/var/tmp}"; fi
  mkdir "$WORK/stage"
  if is_encrypted "$ARCHIVE"; then
    [ "$NO_ENCRYPT" -eq 0 ] || die "$ARCHIVE is not a plain .tar.gz (it looks encrypted); drop --no-encrypt"
    have gpg || die "gpg is not installed, and the archive is encrypted"
    read_passphrase 0
    decrypt_from "$ARCHIVE" 2>"$WORK/gpg.err" | tar -C "$WORK/stage" -xzf - 2>/dev/null ||
      die "could not open the archive: wrong passphrase, or the file is damaged"
  else
    tar -C "$WORK/stage" -xzf "$ARCHIVE" 2>/dev/null || die "could not open the archive: the file is damaged or not a backup"
  fi
  [ -f "$WORK/stage/manifest.tsv" ] || die "this is not an archive made by $PROG (no manifest)"

  local first=1 a b c d e f g
  while IFS=$TAB read -r a b c d e f g; do
    if [ "$first" -eq 1 ]; then
      first=0
      [ "$a" = "head-control-backup" ] || die "this is not an archive made by $PROG"
      [ "$b" -le "$SCRIPT_VERSION" ] 2>/dev/null || die "the archive was made by a newer version of this script (format $b); use that version to restore it"
      continue
    fi
    case "$a" in
      created) M_CREATED=$b ;;
      host) M_HOST=$b ;;
      stopped) M_STOPPED=$b ;;
      note) M_NOTES+=("$b") ;;
      component) M_COMPONENTS+=("$b$TAB$c$TAB$d") ;;
      path) M_PATHS+=("$b$TAB$c$TAB$d$TAB$e$TAB$f$TAB$g") ;;
      vlabel) M_VLABELS+=("$b$TAB$c$TAB$d") ;;
      composedir) M_COMPOSEDIRS+=("$b$TAB$c") ;;
      image) M_IMAGES+=("$b$TAB$c") ;;
      container) M_XCONTAINERS+=("$b$TAB$c") ;;
    esac
  done <"$WORK/stage/manifest.tsv"
  [ ${#M_PATHS[@]} -gt 0 ] || die "the archive holds nothing"
}

wanted() { # component
  [ ${#ONLY[@]} -eq 0 ] && return 0
  local o
  for o in "${ONLY[@]}"; do [ "$o" = "$1" ] && return 0; done
  return 1
}

print_contents() {
  say "Archive:  $ARCHIVE"
  say "Made:     $M_CREATED on $M_HOST$([ "$M_STOPPED" = no ] && printf ' (copied while the services ran)')"
  local line n k t
  for line in ${M_COMPONENTS[@]+"${M_COMPONENTS[@]}"}; do
    IFS=$TAB read -r n k t <<<"$line"
    local img=""
    local il
    for il in ${M_IMAGES[@]+"${M_IMAGES[@]}"}; do
      [ "${il%%"$TAB"*}" = "$n" ] && img=${il#*"$TAB"}
    done
    case "$k" in
      docker) say "Service:  $n — container \"$t\"${img:+, image $img}" ;;
      systemd) say "Service:  $n — systemd unit \"$t\"" ;;
      *) say "Service:  $n" ;;
    esac
  done
  for line in ${M_XCONTAINERS[@]+"${M_XCONTAINERS[@]}"}; do
    IFS=$TAB read -r n t <<<"$line"
    say "Also:     container \"$n\"$([ "$t" = - ] || printf ', image %s' "$t") (copied while it ran)"
  done
  for line in ${M_NOTES[@]+"${M_NOTES[@]}"}; do say "Note:     $line"; done
  say "Contents:"
  local id comp type kind src vol size
  for line in "${M_PATHS[@]}"; do
    IFS=$TAB read -r id comp type kind src vol <<<"$line"
    size=$(du -h "$WORK/stage/paths/$id.tar" 2>/dev/null | cut -f1)
    printf '  %-12s %-5s %s%s  [%s]\n' "$comp" "$kind" "$src" \
      "$([ "$type" = volume ] && printf '  (volume %s)' "$vol")" "${size:-?}"
  done
}

do_list() {
  open_archive
  print_contents
}

# ---- restore ---------------------------------------------------------------

# Where a path of the archive goes on this machine. A volume is found by its
# name; everything else returns to where it was. For a volume that does not
# exist yet the answer is empty: it is created after the confirmation.
restore_target() { # type source volume
  local type=$1 src=$2 vol=$3
  if [ "$type" != volume ]; then
    printf '%s' "$src"
    return 0
  fi
  docker_ok || die "the archive holds the Docker volume \"$vol\", but docker is not available here"
  if "$DOCKER" volume inspect "$vol" >/dev/null 2>&1; then
    "$DOCKER" volume inspect --format '{{.Mountpoint}}' "$vol"
  fi
}

create_volume() { # volume ; prints its mountpoint
  local vol=$1 args=() line v k val
  for line in ${M_VLABELS[@]+"${M_VLABELS[@]}"}; do
    IFS=$TAB read -r v k val <<<"$line"
    [ "$v" = "$vol" ] && args+=(--label "$k=$val")
  done
  "$DOCKER" volume create ${args[@]+"${args[@]}"} "$vol" >/dev/null || die "cannot create the volume $vol"
  "$DOCKER" volume inspect --format '{{.Mountpoint}}' "$vol"
}

do_restore() {
  [ "$(id -u)" -eq 0 ] || [ -n "${HEAD_CONTROL_BACKUP_ALLOW_NON_ROOT:-}" ] ||
    die "run this as root (sudo): the files are restored with their original owners"
  open_archive
  print_contents
  say ""

  STOP_CMD[headscale]=$HS_STOP_CMD
  START_CMD[headscale]=$HS_START_CMD
  STOP_CMD[head-control]=$HC_STOP_CMD
  START_CMD[head-control]=$HC_START_CMD

  # How each service runs comes from the archive, unless said otherwise now.
  local line n k t spec missing=()
  for line in ${M_COMPONENTS[@]+"${M_COMPONENTS[@]}"}; do
    IFS=$TAB read -r n k t <<<"$line"
    wanted "$n" || continue
    spec=$([ "$n" = headscale ] && echo "$HS_SPEC" || echo "$HC_SPEC")
    if [ "$spec" != auto ]; then
      case "$spec" in
        none) continue ;;
        docker:*) k=docker t=${spec#docker:} ;;
        systemd:*) k=systemd t=${spec#systemd:} ;;
        cmd) k=cmd t=- ;;
        *) die "--$n takes docker:NAME, systemd:UNIT, cmd or none, not \"$spec\"" ;;
      esac
    fi
    case "$k" in
      docker)
        if docker_ok && container_exists "$t"; then
          KIND[$n]=docker TARGET[$n]=$t
        else
          missing+=("$n")
        fi
        ;;
      systemd)
        if unit_exists "$t"; then
          KIND[$n]=systemd TARGET[$n]=$t
        else
          missing+=("$n")
        fi
        ;;
      cmd) KIND[$n]=cmd TARGET[$n]=- ;;
    esac
  done

  # Work out every target first, so nothing is touched if one cannot be found.
  local ids=() targets=() comps=() members=() newvols=() id comp type kind src vol target
  for line in "${M_PATHS[@]}"; do
    IFS=$TAB read -r id comp type kind src vol <<<"$line"
    wanted "$comp" || continue
    [ -f "$WORK/stage/paths/$id.tar" ] || die "the archive is incomplete: the copy of $src is missing"
    target=$(restore_target "$type" "$src" "$vol")
    if [ -z "$target" ]; then
      newvols+=("$vol") # created after the confirmation
    else
      check_path_chars "$target"
      newvols+=("")
    fi
    ids+=("$id")
    targets+=("$target")
    comps+=("$comp")
    members+=("$(basename "$src")")
  done
  [ ${#ids[@]} -gt 0 ] || die "nothing in the archive matches --only ${ONLY[*]}"

  say "This will be restored on this machine:"
  local i
  for i in "${!ids[@]}"; do
    if [ -n "${newvols[$i]}" ]; then
      printf '  %-12s new Docker volume %s\n' "${comps[$i]}" "${newvols[$i]}"
    else
      printf '  %-12s %s%s\n' "${comps[$i]}" "${targets[$i]}" \
        "$([ -e "${targets[$i]}" ] && printf '  (what is there now is moved aside)')"
    fi
  done
  if [ "$ASSUME_YES" -eq 0 ]; then
    [ -t 0 ] || die "refusing to overwrite without a confirmation: add --yes"
    local answer
    read -r -p "Restore now? Type yes: " answer
    [ "$answer" = yes ] || die "nothing was changed"
  fi

  stop_all
  # After a restore every service that exists here is started, also one that
  # was already down (which is likely when its data had been lost).
  STOPPED=()
  for n in headscale head-control; do
    [ -z "${KIND[$n]:-}" ] || STOPPED+=("$n")
  done
  RESTORING=1

  local stamp parent base aside tarfile
  stamp=$(date -u +%Y%m%d-%H%M%S)
  say "Restoring"
  for i in "${!ids[@]}"; do
    if [ -n "${newvols[$i]}" ]; then
      targets[i]=$(create_volume "${newvols[$i]}")
      [ -n "${targets[$i]}" ] || die "cannot find where the volume ${newvols[$i]} is on disk"
    fi
    target=${targets[$i]}
    tarfile="$WORK/stage/paths/${ids[$i]}.tar"
    parent=$(dirname "$target")
    base=$(basename "$target")
    mkdir -p "$parent"
    aside="$target.before-restore-$stamp"
    if [ ! -e "$target" ] && [ ! -L "$target" ]; then
      :
    elif mv -- "$target" "$aside" 2>/dev/null; then
      MOVED+=("$aside")
    elif [ -d "$target" ]; then
      # A mount point cannot be renamed: its content is kept in a folder
      # inside it, and the copy is unpacked around that folder.
      aside="$target/.before-restore-$stamp"
      mkdir "$aside"
      find "$target" -mindepth 1 -maxdepth 1 ! -name ".before-restore-$stamp" -exec mv -t "$aside" -- {} +
      MOVED+=("$aside")
      tar -C "$target" --numeric-owner --strip-components=1 -xpf "$tarfile"
      say "  ${comps[$i]}: $target"
      continue
    else
      die "cannot move $target out of the way"
    fi
    # The copy was made as "<name>" inside its parent directory. It is unpacked
    # under that name and, where the name differs here (a volume's directory
    # is always "_data"), renamed.
    if [ "${members[$i]}" = "$base" ]; then
      tar -C "$parent" --numeric-owner -xpf "$tarfile"
    else
      mkdir "$parent/.restore-$stamp-$i"
      tar -C "$parent/.restore-$stamp-$i" --numeric-owner -xpf "$tarfile"
      mv -- "$parent/.restore-$stamp-$i/${members[$i]}" "$target"
      rmdir "$parent/.restore-$stamp-$i"
    fi
    say "  ${comps[$i]}: $target"
  done
  RESTORING=0

  if [ "$NO_START" -eq 0 ]; then
    start_stopped
  else
    STOPPED=()
  fi

  # Other containers were not stopped. One that is running still holds the
  # files from before; a restart makes it take the restored ones.
  if wanted extra; then
    for line in ${M_XCONTAINERS[@]+"${M_XCONTAINERS[@]}"}; do
      IFS=$TAB read -r n t <<<"$line"
      if docker_ok && container_exists "$n"; then
        if [ "$NO_START" -eq 0 ]; then
          say "  restarting $n"
          "$DOCKER" restart "$n" >/dev/null || warn "could not restart $n — restart it by hand"
        fi
      else
        missing+=("$n")
      fi
    done
  fi

  say ""
  say "Restore finished."
  if [ ${#MOVED[@]} -gt 0 ]; then
    say "What was there before was kept. Once everything works, remove:"
    for target in "${MOVED[@]}"; do say "  $target"; done
  fi
  if [ ${#missing[@]} -gt 0 ]; then
    say "Not started, because it does not exist on this machine yet: ${missing[*]}"
    local shown=""
    for line in ${M_COMPOSEDIRS[@]+"${M_COMPOSEDIRS[@]}"}; do
      IFS=$TAB read -r n t <<<"$line"
      case " $shown " in *" $t "*) continue ;; esac
      shown="$shown $t"
      say "  create it with: cd $t && docker compose up -d"
    done
    [ -n "$shown" ] || say "  install or create the service, then start it; its files are in place"
  fi
}

# ---- main ------------------------------------------------------------------

parse_args "$@"
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

case "$CMD" in
  backup) do_backup ;;
  list) do_list ;;
  restore) do_restore ;;
esac
