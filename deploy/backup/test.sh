#!/usr/bin/env bash
# Tests for head-control-backup.sh. They use made-up files and a stand-in for
# the docker command, so they change nothing outside a temporary directory.
#
#   ./test.sh            (as root it also checks that file owners survive)
#
# CI additionally backs up and restores real containers (see ci.yaml).

set -euo pipefail

HERE=$(cd "$(dirname "$0")" && pwd)
SCRIPT="$HERE/head-control-backup.sh"
T=$(mktemp -d)
trap 'rm -rf "$T"' EXIT
export HEAD_CONTROL_BACKUP_ALLOW_NON_ROOT=1

FAILED=0
ok() { printf 'ok    %s\n' "$1"; }
fail() {
  printf 'FAIL  %s\n' "$1"
  FAILED=1
}
check() { # description command...
  local what=$1
  shift
  if "$@" >/dev/null 2>&1; then ok "$what"; else fail "$what"; fi
}
newest() { # directory name-pattern : the one archive in a directory
  find "$1" -maxdepth 1 -type f -name "$2" | sort | sed -n '1p'
}
refute() {
  local what=$1
  shift
  if "$@" >/dev/null 2>&1; then fail "$what"; else ok "$what"; fi
}

# ---------------------------------------------------------------------------
# 1. Services with their own stop and start commands, encrypted archive.
# ---------------------------------------------------------------------------
A="$T/a"
mkdir -p "$A/etc-headscale" "$A/var-headscale/sub" "$A/hc-data" "$A/out"
printf 'server_url: https://hs.example.org\ndatabase:\n  type: sqlite\n' >"$A/etc-headscale/config.yaml"
printf 'database-bytes\n' >"$A/var-headscale/db.sqlite"
printf 'privkey:abc\n' >"$A/var-headscale/noise_private.key"
chmod 600 "$A/var-headscale/noise_private.key"
printf 'nested\n' >"$A/var-headscale/sub/file with spaces.txt"
printf 'hc-database\n' >"$A/hc-data/headcontrol.db"
printf 'extra\n' >"$A/extra.txt"
printf 'correct horse battery staple\n' >"$A/pw"
printf 'wrong passphrase\n' >"$A/badpw"
if [ "$(id -u)" -eq 0 ]; then chown -R 65532:65532 "$A/hc-data"; fi
cp -a "$A/etc-headscale" "$A/var-headscale" "$A/hc-data" "$A/extra.txt" "$T/" # the reference copy
mkdir "$T/ref-a" && mv "$T/etc-headscale" "$T/var-headscale" "$T/hc-data" "$T/extra.txt" "$T/ref-a/"

common_a=(
  --headscale cmd --headscale-path "$A/etc-headscale" --headscale-path "$A/var-headscale"
  --headscale-stop-cmd "echo stop-headscale >> '$A/log'" --headscale-start-cmd "echo start-headscale >> '$A/log'"
  --head-control cmd --head-control-path "$A/hc-data"
  --head-control-stop-cmd "echo stop-head-control >> '$A/log'" --head-control-start-cmd "echo start-head-control >> '$A/log'"
)

"$SCRIPT" backup "${common_a[@]}" --include "$A/extra.txt" --passphrase-file "$A/pw" --out "$A/out" >"$A/backup.out" 2>&1 ||
  { cat "$A/backup.out"; fail "backup runs"; }
ARCHIVE=$(newest "$A/out" 'head-control-backup-*.tar.gz.gpg')
check "an encrypted archive is written" test -s "$ARCHIVE"
check "the archive is readable by its owner only" test "$(stat -c %a "$ARCHIVE")" = 600
refute "the archive is not a plain gzip file" gzip -t "$ARCHIVE"
refute "the archive does not hold the key in clear text" grep -q 'privkey:abc' "$ARCHIVE"
check "services are stopped and started in order" test "$(tr '\n' ' ' <"$A/log")" = "stop-head-control stop-headscale start-headscale start-head-control "
check "no working directory is left behind" test -z "$(find "$A/out" -name '.head-control-backup.*')"

"$SCRIPT" list "$ARCHIVE" --passphrase-file "$A/pw" >"$A/list.out" 2>&1 || fail "list runs"
check "list names the database directory" grep -q "$A/var-headscale" "$A/list.out"
check "list names the extra file" grep -q "$A/extra.txt" "$A/list.out"

refute "a wrong passphrase is refused" "$SCRIPT" list "$ARCHIVE" --passphrase-file "$A/badpw"
refute "a restore without --yes and without a terminal is refused" \
  "$SCRIPT" restore "$ARCHIVE" "${common_a[@]}" --passphrase-file "$A/pw" </dev/null

# Lose everything, then restore.
: >"$A/log"
rm -rf "$A/var-headscale" "$A/hc-data"
printf 'changed\n' >"$A/etc-headscale/config.yaml"
printf 'changed\n' >"$A/extra.txt"
refute "a wrong passphrase changes nothing" "$SCRIPT" restore "$ARCHIVE" "${common_a[@]}" --passphrase-file "$A/badpw" --yes
check "…the changed file is still the changed one" grep -q changed "$A/etc-headscale/config.yaml"

"$SCRIPT" restore "$ARCHIVE" "${common_a[@]}" --passphrase-file "$A/pw" --yes >"$A/restore.out" 2>&1 ||
  { cat "$A/restore.out"; fail "restore runs"; }
check "headscale's config is back" diff -r "$T/ref-a/etc-headscale" "$A/etc-headscale"
check "headscale's data is back" diff -r "$T/ref-a/var-headscale" "$A/var-headscale"
check "Head-Control's data is back" diff -r "$T/ref-a/hc-data" "$A/hc-data"
check "the extra file is back" diff "$T/ref-a/extra.txt" "$A/extra.txt"
check "the key file kept its mode" test "$(stat -c %a "$A/var-headscale/noise_private.key")" = 600
if [ "$(id -u)" -eq 0 ]; then
  check "file owners survive" test "$(stat -c %u:%g "$A/hc-data/headcontrol.db")" = 65532:65532
fi
check "what was there before is kept aside" test -n "$(find "$A" -maxdepth 1 -name 'etc-headscale.before-restore-*')"
check "the restore names what it kept" grep -q 'before-restore' "$A/restore.out"
check "services are stopped and started around a restore" test "$(tr '\n' ' ' <"$A/log")" = "stop-head-control stop-headscale start-headscale start-head-control "

# ---------------------------------------------------------------------------
# 2. Plain archive, and restoring one part only.
# ---------------------------------------------------------------------------
"$SCRIPT" backup "${common_a[@]}" --no-encrypt --out "$A/plain" >/dev/null 2>&1 || fail "plain backup runs"
PLAIN=$(newest "$A/plain" 'head-control-backup-*.tar.gz')
check "a plain archive is a gzip file" gzip -t "$PLAIN"
printf 'changed\n' >"$A/hc-data/headcontrol.db"
printf 'changed\n' >"$A/var-headscale/db.sqlite"
"$SCRIPT" restore "$PLAIN" "${common_a[@]}" --only head-control --yes >/dev/null 2>&1 || fail "partial restore runs"
check "--only head-control restores Head-Control" diff -r "$T/ref-a/hc-data" "$A/hc-data"
check "--only head-control leaves headscale alone" grep -q changed "$A/var-headscale/db.sqlite"
refute "an encrypted archive is not taken for a plain one" "$SCRIPT" list "$ARCHIVE" --no-encrypt

# ---------------------------------------------------------------------------
# 3. A PostgreSQL database is not in headscale's files: say so.
# ---------------------------------------------------------------------------
printf 'database:\n  type: postgres\n' >"$A/etc-headscale/config.yaml"
refute "PostgreSQL stops the backup unless acknowledged" "$SCRIPT" backup "${common_a[@]}" --no-encrypt --out "$A/pg"
check "…and --database-external lets it through" "$SCRIPT" backup "${common_a[@]}" --no-encrypt --database-external --out "$A/pg"

# ---------------------------------------------------------------------------
# 4. A natively installed headscale that keeps its database elsewhere.
# ---------------------------------------------------------------------------
N="$T/n"
mkdir -p "$N/etc" "$N/elsewhere" "$N/out"
printf 'elsewhere-db\n' >"$N/elsewhere/db.sqlite"
printf 'database:\n  type: sqlite\n  sqlite:\n    path: %s\nnoise:\n  private_key_path: "%s"\n' \
  "$N/elsewhere/db.sqlite" "$N/elsewhere/noise.key" >"$N/etc/config.yaml"
printf 'k\n' >"$N/elsewhere/noise.key"
"$SCRIPT" backup --headscale cmd --headscale-path "$N/etc" --head-control none --no-encrypt --out "$N/out" >"$N/backup.out" 2>&1 ||
  { cat "$N/backup.out"; fail "native backup runs"; }
NATIVE=$(newest "$N/out" '*.tar.gz')
"$SCRIPT" list "$NATIVE" >"$N/list.out" 2>&1 || true
check "a database named in the config is taken too" grep -q "$N/elsewhere/db.sqlite" "$N/list.out"
check "a key named in the config is taken too" grep -q "$N/elsewhere/noise.key" "$N/list.out"

# ---------------------------------------------------------------------------
# 5. Docker: containers found by name, their mounts, volumes, compose files.
#    A stand-in "docker" answers from files in $D/state.
# ---------------------------------------------------------------------------
D="$T/d"
S="$D/state"
mkdir -p "$S/containers/headscale" "$S/containers/head-control" "$S/volumes" "$D/bin" "$D/out" \
  "$D/stack/headscale-config" "$S/volumes/stack_headscale-data/_data" "$S/volumes/stack_head-control-data/_data"
printf 'listen_addr: 0.0.0.0:8080\n' >"$D/stack/headscale-config/config.yaml"
printf 'services: {}\n' >"$D/stack/docker-compose.yaml"
printf 'ADMIN_PASSWORD_HASH=xyz\n' >"$D/stack/.env"
printf 'hs-db\n' >"$S/volumes/stack_headscale-data/_data/db.sqlite"
printf 'hc-db\n' >"$S/volumes/stack_head-control-data/_data/headcontrol.db"
US=$'\x1f'
{
  printf 'bind%s%s%s\n' "$US" "$US" "$D/stack/headscale-config"
  printf 'volume%sstack_headscale-data%s%s\n' "$US" "$US" "$S/volumes/stack_headscale-data/_data"
  printf 'bind%s%s/var/run/docker.sock\n' "$US" "$US"
} >"$S/containers/headscale/mounts"
{
  printf 'volume%sstack_head-control-data%s%s\n' "$US" "$US" "$S/volumes/stack_head-control-data/_data"
  # the same config, mounted read-only into Head-Control: one copy is enough
  printf 'bind%s%s%s\n' "$US" "$US" "$D/stack/headscale-config"
} >"$S/containers/head-control/mounts"
for c in headscale head-control; do
  echo true >"$S/containers/$c/running"
  echo "$D/stack" >"$S/containers/$c/working_dir"
  echo "$D/stack/docker-compose.yaml" >"$S/containers/$c/config_files"
done
echo "headscale/headscale:v0.29.9" >"$S/containers/headscale/image"
echo "ghcr.io/panagiotis1226/head-control:0.2.4" >"$S/containers/head-control/image"
for v in stack_headscale-data stack_head-control-data; do
  printf 'com.docker.compose.project%sstack\ncom.docker.compose.volume%s%s\n' "$US" "$US" "${v#stack_}" >"$S/volumes/$v/labels"
done

cat >"$D/bin/docker" <<'SHIM'
#!/usr/bin/env bash
# Stand-in for docker: answers the few questions head-control-backup.sh asks.
set -euo pipefail
S=${FAKE_DOCKER_STATE:?}
echo "$*" >>"$S/calls"
cmd=$1
shift
case "$cmd" in
  version) exit 0 ;;
  ps) ls "$S/containers" ;;
  stop) echo false >"$S/containers/$1/running"; echo "stop $1" >>"$S/log" ;;
  start) echo true >"$S/containers/$1/running"; echo "start $1" >>"$S/log" ;;
  restart) echo true >"$S/containers/$1/running"; echo "restart $1" >>"$S/log" ;;
  inspect)
    fmt=""
    name=""
    while [ $# -gt 0 ]; do
      case "$1" in
        --type) shift 2 ;;
        --format) fmt=$2; shift 2 ;;
        *) name=$1; shift ;;
      esac
    done
    [ -d "$S/containers/$name" ] || exit 1
    case "$fmt" in
      "") ;;
      *State.Running*) cat "$S/containers/$name/running" ;;
      *range\ .Mounts*) cat "$S/containers/$name/mounts" ;;
      *compose.service*) cat "$S/containers/$name/service" 2>/dev/null || echo "<no value>" ;;
      *working_dir*) cat "$S/containers/$name/working_dir" 2>/dev/null || echo "<no value>" ;;
      *config_files*) cat "$S/containers/$name/config_files" 2>/dev/null || echo "<no value>" ;;
      *environment_file*) echo "<no value>" ;;
      *Config.Image*) cat "$S/containers/$name/image" ;;
      *) echo "unexpected format: $fmt" >&2; exit 2 ;;
    esac
    ;;
  volume)
    sub=$1
    shift
    case "$sub" in
      inspect)
        fmt=""
        name=""
        while [ $# -gt 0 ]; do
          case "$1" in
            --format) fmt=$2; shift 2 ;;
            *) name=$1; shift ;;
          esac
        done
        [ -d "$S/volumes/$name" ] || exit 1
        case "$fmt" in
          *Mountpoint*) echo "$S/volumes/$name/_data" ;;
          *Labels*) cat "$S/volumes/$name/labels" 2>/dev/null || true ;;
        esac
        ;;
      create)
        labels=""
        name=""
        while [ $# -gt 0 ]; do
          case "$1" in
            --label) labels="$labels$2"$'\n'; shift 2 ;;
            *) name=$1; shift ;;
          esac
        done
        mkdir -p "$S/volumes/$name/_data"
        printf '%s' "$labels" >"$S/volumes/$name/created-with-labels"
        echo "$name"
        ;;
    esac
    ;;
  *) echo "unexpected docker command: $cmd" >&2; exit 2 ;;
esac
SHIM
chmod +x "$D/bin/docker"
export FAKE_DOCKER_STATE="$S"
export HEAD_CONTROL_BACKUP_DOCKER="$D/bin/docker"

mkdir "$T/ref-d"
cp -a "$D/stack" "$T/ref-d/stack"
cp -a "$S/volumes/stack_headscale-data/_data" "$T/ref-d/hs-data"
cp -a "$S/volumes/stack_head-control-data/_data" "$T/ref-d/hc-data"

"$SCRIPT" backup --no-encrypt --out "$D/out" >"$D/backup.out" 2>&1 || { cat "$D/backup.out"; fail "docker backup runs"; }
DARCH=$(newest "$D/out" '*.tar.gz')
"$SCRIPT" list "$DARCH" >"$D/list.out" 2>&1 || fail "docker list runs"
check "containers are found by their names" grep -q 'container "headscale"' "$D/list.out"
check "the image of a container is recorded" grep -q 'head-control:0.2.4' "$D/list.out"
check "a bind mount is in the archive" grep -q "$D/stack/headscale-config" "$D/list.out"
check "a volume is in the archive, by name" grep -q 'volume stack_headscale-data' "$D/list.out"
check "the compose file is in the archive" grep -q "$D/stack/docker-compose.yaml" "$D/list.out"
check "the .env file is in the archive" grep -q "$D/stack/.env" "$D/list.out"
refute "the docker socket is not" grep -q 'docker.sock' "$D/list.out"
check "a mount shared by both containers is copied once" test "$(grep -c "$D/stack/headscale-config" "$D/list.out")" = 1
check "both containers were stopped and started" test "$(tr '\n' ' ' <"$S/log")" = "stop head-control stop headscale start headscale start head-control "
check "both containers run again" test "$(cat "$S/containers/headscale/running")$(cat "$S/containers/head-control/running")" = truetrue

# A new machine: no containers, no volumes, no files.
rm -rf "$S/containers" "$S/volumes" "$D/stack"
mkdir -p "$S/containers" "$S/volumes"
"$SCRIPT" restore "$DARCH" --yes >"$D/restore.out" 2>&1 || { cat "$D/restore.out"; fail "docker restore runs"; }
check "the compose directory is back" diff -r "$T/ref-d/stack" "$D/stack"
check "headscale's volume is created and filled" diff -r "$T/ref-d/hs-data" "$S/volumes/stack_headscale-data/_data"
check "Head-Control's volume is created and filled" diff -r "$T/ref-d/hc-data" "$S/volumes/stack_head-control-data/_data"
check "a new volume gets compose's labels" grep -q 'com.docker.compose.project=stack' "$S/volumes/stack_headscale-data/created-with-labels"
check "the restore says how to create the containers" grep -q "cd $D/stack && docker compose up -d" "$D/restore.out"

# The same machine, volumes still there: their content is replaced. The
# container exists but is down, as after a crash; a restore starts it.
printf 'changed\n' >"$S/volumes/stack_headscale-data/_data/db.sqlite"
mkdir -p "$S/containers/headscale"
echo false >"$S/containers/headscale/running"
: >"$S/log"
"$SCRIPT" restore "$DARCH" --only headscale --yes >"$D/restore2.out" 2>&1 || { cat "$D/restore2.out"; fail "second docker restore runs"; }
check "an existing volume gets the archived content" diff -r "$T/ref-d/hs-data" "$S/volumes/stack_headscale-data/_data"
check "…and its old content is kept aside" test -n "$(find "$S/volumes/stack_headscale-data" -maxdepth 1 -name '_data.before-restore-*')"
check "a container that was down is started after a restore" test "$(tr '\n' ' ' <"$S/log")" = "start headscale "

# ---------------------------------------------------------------------------
# 5b. Containers under other names are found by their image; other containers
#     can be taken along by name.
# ---------------------------------------------------------------------------
D2="$T/d2"
S2="$D2/state"
mkdir -p "$S2/containers" "$S2/volumes" "$D2/out" "$D2/hs-etc" "$D2/hc-data" "$D2/caddy" "$D2/unrelated"
export FAKE_DOCKER_STATE="$S2"
container() { # name image mount-source [compose-service]
  mkdir -p "$S2/containers/$1"
  echo true >"$S2/containers/$1/running"
  echo "$2" >"$S2/containers/$1/image"
  printf 'bind%s%s%s\n' "$US" "$US" "$3" >"$S2/containers/$1/mounts"
  if [ -n "${4:-}" ]; then echo "$4" >"$S2/containers/$1/service"; fi
}
printf 'hs\n' >"$D2/hs-etc/config.yaml"
printf 'hc\n' >"$D2/hc-data/headcontrol.db"
printf 'example.org { }\n' >"$D2/caddy/Caddyfile"
printf 'nothing to do with it\n' >"$D2/unrelated/file"
container my-tailnet-server "headscale/headscale:0.29.9" "$D2/hs-etc"
container head-control-head-control-1 "ghcr.io/panagiotis1226/head-control:latest" "$D2/hc-data" head-control
container caddy "caddy:2" "$D2/caddy"
container some-ui "ghcr.io/example/headscale-ui:1" "$D2/unrelated"

"$SCRIPT" backup --no-encrypt --out "$D2/out" >"$D2/backup.out" 2>&1 || { cat "$D2/backup.out"; fail "backup with other names runs"; }
A2=$(newest "$D2/out" '*.tar.gz')
"$SCRIPT" list "$A2" >"$D2/list.out" 2>&1 || fail "list runs"
check "headscale is found by its image under another name" grep -q 'container "my-tailnet-server"' "$D2/list.out"
check "Head-Control is found under compose's name for it" grep -q 'container "head-control-head-control-1"' "$D2/list.out"
check "the backup says which container it took" grep -q 'head-control: runs in the container "head-control-head-control-1"' "$D2/backup.out"
refute "a container with a similar image name is not taken" grep -q "$D2/unrelated" "$D2/list.out"
refute "another container is not taken unless named" grep -q "$D2/caddy" "$D2/list.out"
check "both were stopped and started" test "$(tr '\n' ' ' <"$S2/log")" = "stop head-control-head-control-1 stop my-tailnet-server start my-tailnet-server start head-control-head-control-1 "

: >"$S2/log"
rm -rf "$D2/out"
"$SCRIPT" backup --no-encrypt --out "$D2/out" --container caddy >"$D2/backup.out" 2>&1 || { cat "$D2/backup.out"; fail "backup with --container runs"; }
A2=$(newest "$D2/out" '*.tar.gz')
"$SCRIPT" list "$A2" >"$D2/list.out" 2>&1 || fail "list runs"
check "--container takes another container's files" grep -q "$D2/caddy" "$D2/list.out"
check "…and the archive names that container" grep -q 'container "caddy", image caddy:2' "$D2/list.out"
refute "…which is not stopped for the backup" grep -q 'stop caddy' "$S2/log"
refute "a container that does not exist is refused" "$SCRIPT" backup --no-encrypt --out "$D2/out" --container nope

printf 'changed\n' >"$D2/caddy/Caddyfile"
: >"$S2/log"
"$SCRIPT" restore "$A2" --yes >"$D2/restore.out" 2>&1 || { cat "$D2/restore.out"; fail "restore with another container runs"; }
check "the other container's file is restored" grep -q 'example.org' "$D2/caddy/Caddyfile"
check "…and that container is restarted last" test "$(tr '\n' ' ' <"$S2/log")" = "stop head-control-head-control-1 stop my-tailnet-server start my-tailnet-server start head-control-head-control-1 restart caddy "

# Two containers that both look like Head-Control: say so, or take the named one.
container hc-staging "ghcr.io/panagiotis1226/head-control:dev" "$D2/unrelated"
if "$SCRIPT" backup --no-encrypt --out "$D2/out2" </dev/null >"$D2/ambiguous.out" 2>&1; then
  fail "two candidates are not guessed between"
else
  ok "two candidates are not guessed between"
fi
check "…and the message names both and the option" grep -q 'hc-staging.*--head-control-container NAME\|head-control-head-control-1.*--head-control-container NAME' "$D2/ambiguous.out"
: >"$S2/log"
"$SCRIPT" backup --no-encrypt --out "$D2/out3" --head-control-container hc-staging --headscale-container my-tailnet-server </dev/null >"$D2/named.out" 2>&1 || { cat "$D2/named.out"; fail "backup with named containers runs"; }
check "--head-control-container picks the one named" grep -q 'stop hc-staging' "$S2/log"
refute "…and leaves the other alone" grep -q 'stop head-control-head-control-1' "$S2/log"
unset HEAD_CONTROL_BACKUP_DOCKER FAKE_DOCKER_STATE

# ---------------------------------------------------------------------------
# 5c. Help, the plan, and the guided way (answers come from a pipe here).
# ---------------------------------------------------------------------------
G="$T/g"
SG="$G/state"
mkdir -p "$SG/containers" "$SG/volumes" "$G/hs-etc" "$G/hc-data" "$G/caddy" "$G/backups"
export FAKE_DOCKER_STATE="$SG"
export HEAD_CONTROL_BACKUP_DOCKER="$D/bin/docker"
gcontainer() { # name image mount-source
  mkdir -p "$SG/containers/$1"
  echo true >"$SG/containers/$1/running"
  echo "$2" >"$SG/containers/$1/image"
  printf 'bind%s%s%s\n' "$US" "$US" "$3" >"$SG/containers/$1/mounts"
}
printf 'hs\n' >"$G/hs-etc/config.yaml"
printf 'hc\n' >"$G/hc-data/headcontrol.db"
printf 'example.org { }\n' >"$G/caddy/Caddyfile"
gcontainer headscale "headscale/headscale:0.29.9" "$G/hs-etc"
gcontainer stack-head-control-1 "ghcr.io/panagiotis1226/head-control:latest" "$G/hc-data"
gcontainer caddy "caddy:2" "$G/caddy"

if "$SCRIPT" </dev/null >"$G/noargs.out" 2>&1; then
  fail "without arguments and nobody to ask, it does nothing"
else
  ok "without arguments and nobody to ask, it does nothing"
fi
check "…and shows the short help" grep -q 'asks what you want to do' "$G/noargs.out"
check "the short help fits one screen" test "$("$SCRIPT" --help | wc -l)" -le 24
check "help backup explains a backup" sh -c "'$SCRIPT' help backup | grep -q 'What it takes'"
check "backup --help is the same page" sh -c "'$SCRIPT' backup --help | grep -q 'What it takes'"
check "help restore says nothing is deleted" sh -c "'$SCRIPT' help restore | grep -q 'Nothing is deleted'"
check "help examples has a cron line" sh -c "'$SCRIPT' help examples | grep -q 'passphrase-file'"
check "help all lists every option" sh -c "'$SCRIPT' help all | grep -q -- '--database-external'"
if "$SCRIPT" bakcup >"$G/typo.out" 2>&1; then
  fail "a mistyped command is refused"
else
  ok "a mistyped command is refused"
fi
check "…with the list of commands" grep -q 'there is no command "bakcup"' "$G/typo.out"

# plan: says what would happen and touches nothing.
: >"$SG/log"
"$SCRIPT" plan --out "$G/backups" --container caddy >"$G/plan.out" 2>&1 || { cat "$G/plan.out"; fail "plan runs"; }
check "plan names what would be copied" grep -q "$G/hs-etc" "$G/plan.out"
check "plan names the other container" grep -q "$G/caddy" "$G/plan.out"
check "plan says what would be stopped" grep -q 'would stop head-control headscale' "$G/plan.out"
check "plan ends with the command to run" grep -q -- "backup --out $G/backups --container caddy" "$G/plan.out"
check "plan stops nothing" test ! -s "$SG/log"
check "plan writes nothing" test -z "$(find "$G/backups" -type f)"

# The guided way: menu → backup → where → which others → go → passphrase.
: >"$SG/log"
printf '1\n%s\ncaddy\ny\nguided passphrase 1\nguided passphrase 1\n' "$G/backups" |
  HEAD_CONTROL_BACKUP_ASSUME_TTY=1 "$SCRIPT" >"$G/guided.out" 2>&1 || { cat "$G/guided.out"; fail "guided backup runs"; }
GARCH=$(newest "$G/backups" 'head-control-backup-*.tar.gz.gpg')
check "the guided backup writes an encrypted file where it was told" test -s "$GARCH"
check "it shows the menu" grep -q '1) Make a backup' "$G/guided.out"
check "it names the other containers it found" grep -q 'Other containers on this machine: caddy' "$G/guided.out"
check "it ends with what to do next" grep -q 'copy that file off this server' "$G/guided.out"
check "it prints the same command for next time" grep -q -- "backup --out $G/backups --head-control-container stack-head-control-1 --container caddy" "$G/guided.out"
echo 'guided passphrase 1' >"$G/pw"
check "the guided backup took the other container" sh -c "'$SCRIPT' list '$GARCH' --passphrase-file '$G/pw' | grep -q '$G/caddy'"

# Saying no at the last question changes nothing.
: >"$SG/log"
rm -rf "$G/none"
if printf '1\n%s\n\nn\n' "$G/none" | HEAD_CONTROL_BACKUP_ASSUME_TTY=1 "$SCRIPT" >"$G/no.out" 2>&1; then
  fail "answering no stops the backup"
else
  ok "answering no stops the backup"
fi
check "…before anything is stopped or written" test ! -s "$SG/log" -a ! -e "$G/none"
check "quitting the menu does nothing" sh -c "printf 'q\n' | HEAD_CONTROL_BACKUP_ASSUME_TTY=1 '$SCRIPT' | grep -q 'Nothing was done'"

# Restore without a file name: the script offers the files it finds.
printf 'changed\n' >"$G/hs-etc/config.yaml"
printf '1\nguided passphrase 1\nyes\n' |
  HEAD_CONTROL_BACKUP_ASSUME_TTY=1 "$SCRIPT" restore --out "$G/backups" >"$G/grestore.out" 2>&1 || { cat "$G/grestore.out"; fail "guided restore runs"; }
check "it lists the backup files to choose from" grep -q "1) $GARCH" "$G/grestore.out"
check "the chosen file is restored" grep -q '^hs$' "$G/hs-etc/config.yaml"
printf 'changed\n' >"$G/hs-etc/config.yaml"
printf '1\nguided passphrase 1\nno\n' |
if   HEAD_CONTROL_BACKUP_ASSUME_TTY=1 "$SCRIPT" restore --out "$G/backups" >"$G/grestore2.out" 2>&1; then
  fail "not typing yes stops a restore"
else
  ok "not typing yes stops a restore"
fi
check "…and leaves the files alone" grep -q changed "$G/hs-etc/config.yaml"
unset HEAD_CONTROL_BACKUP_DOCKER FAKE_DOCKER_STATE

# ---------------------------------------------------------------------------
# 6. A directory that is itself a mount point cannot be renamed.
# ---------------------------------------------------------------------------
M="$T/m"
mkdir -p "$M/data" "$M/out"
if [ "$(id -u)" -eq 0 ] && mount -t tmpfs tmpfs "$M/data" 2>/dev/null; then
  printf 'on-a-mount\n' >"$M/data/db.sqlite"
  "$SCRIPT" backup --headscale cmd --headscale-path "$M/data" --head-control none --no-encrypt --out "$M/out" >/dev/null 2>&1 || fail "mount backup runs"
  printf 'changed\n' >"$M/data/db.sqlite"
  MARCH=$(newest "$M/out" '*.tar.gz')
  "$SCRIPT" restore "$MARCH" --headscale cmd --yes >"$M/restore.out" 2>&1 || { cat "$M/restore.out"; fail "mount restore runs"; }
  check "a mount point is restored in place" grep -q on-a-mount "$M/data/db.sqlite"
  check "…with its old content kept inside it" test -n "$(find "$M/data" -maxdepth 1 -name '.before-restore-*')"
  umount "$M/data"
else
  printf 'skip  mount point test (needs root and mount)\n'
fi

# ---------------------------------------------------------------------------
if [ "$FAILED" -eq 0 ]; then
  echo "All backup tests passed."
else
  echo "Some backup tests FAILED."
  exit 1
fi
