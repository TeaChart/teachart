// Copyright © 2024 TeaChart Authors

package convert

// schedulerScript runs in BusyBox sh. Each run is one background process that owns its containers and
// volumes; others stop it by writing the reason to its stop file and wait until its directory is gone.
const schedulerScript = `set -uf

socket=` + schedulerSocket + `
project_mount=` + schedulerProjectDir + `
volume_mounts=` + schedulerVolumesDir + `
state=/run/teachart
runs=$state/runs
ended=$state/ended
label=io.teachart.cronjob
stop_margin=20
interval=60
export COMPOSE_IGNORE_ORPHANS=1 COMPOSE_PATH_SEPARATOR=,

log() { printf '%s %s\n' "$(date -u +%Y-%m-%dT%H:%M:%SZ)" "$*"; }

fail() {
  log "ERROR: $*" >&2
  exit 1
}

connect() {
  [ -S "$socket" ] || fail "cannot access the Docker socket: $socket is missing on the host or not a socket"
  error=$(docker version 2>&1 >/dev/null) || fail "cannot reach Docker through the socket $socket: $error"
}

inspect() { docker inspect --type container --format "$1" "$(hostname)"; }

own_label() { inspect "{{index .Config.Labels \"com.docker.compose.$1\"}}"; }

external_volume() { printf '  "%s": !override {name: "%s", external: true}\n' "$1" "$2"; }

identify() {
  project=$(own_label project) && [ -n "$project" ] || fail "cannot find this container; run it with Docker Compose"
  scheduler=$(own_label service)
  workdir=$(own_label project.working_dir)
  network=$(inspect '{{range $name, $_ := .NetworkSettings.Networks}}{{println $name}}{{end}}' | head -n 1)
  [ -n "$network" ] || fail "this container has no network"
  persistent_volumes=$(inspect '{{range .Mounts}}{{if eq .Type "volume"}}{{println .Destination .Name}}{{end}}{{end}}' |
    while read -r target name; do
      case $target in
        "$volume_mounts"/*) external_volume "${target##*/}" "$name" ;;
      esac
    done)
}

# Compose resolves relative paths to host paths only if the project has the same path here as on the host.
link_project() {
  if ! [ "$workdir" -ef "$project_mount" ]; then
    mkdir -p "$(dirname "$workdir")"
    rmdir "$workdir" 2>/dev/null
    if [ -e "$workdir" ] || ! ln -s "$project_mount" "$workdir"; then
      fail "cannot use the project directory $workdir: the scheduler image has files at the same path; move the project"
    fi
  fi
  COMPOSE_FILE=
  IFS=,
  for file in $(own_label project.config_files); do
    if [ -f "$file" ]; then
      COMPOSE_FILE=$COMPOSE_FILE$file,
    elif [ -z "$COMPOSE_FILE" ]; then
      fail "cannot read the Compose file $file: it must be inside the project directory $workdir"
    else
      log "NOTICE: ignored the Compose file $file because it is not inside the project directory $workdir"
    fi
  done
  unset IFS
  [ -n "$COMPOSE_FILE" ] || fail "this container has no Compose file recorded"
}

list_objects() {
  containers=$(docker ps -aq "$@" 2>/dev/null) && volumes=$(docker volume ls -q "$@" 2>/dev/null) && return
  error="cannot list containers and volumes"
  return 1
}

# Only an empty list means success: a removal can fail because another one is in progress.
remove_objects() {
  list_objects "$@" || return 1
  [ -n "$containers$volumes" ] || return 0
  error=
  [ -z "$containers" ] || error=$(docker rm -fv $containers 2>&1 >/dev/null)
  [ -z "$volumes" ] || error="$error $(docker volume rm $volumes 2>&1 >/dev/null)"
  list_objects "$@" && [ -z "$containers$volumes" ]
}

remove_leftovers() {
  tries=0
  until remove_objects --filter "label=$label.project=$project" --filter "label=$label.scheduler=$scheduler"; do
    tries=$((tries + 1))
    [ $tries -lt 30 ] || fail "cannot remove what an earlier run left behind: $error"
    sleep 1
  done
}

interrupted() {
  if [ -e "$dir/stop" ]; then return 0; fi
  if [ -z "$ACTIVE_DEADLINE_SECONDS" ] || [ "$(date +%s)" -lt $((started + ACTIVE_DEADLINE_SECONDS)) ]; then return 1; fi
  timed_out=1
}

pause() {
  end=$(($(date +%s) + $1))
  while [ "$(date +%s)" -lt "$end" ]; do
    if interrupted; then return 1; fi
    sleep 1
  done
}

launch() {
  : >"$dir/$1.pid"
  (
    COMPOSE_FILE=$COMPOSE_FILE$dir/override.yaml docker-compose -p "$project" --project-directory "$workdir" \
      --profile "$TASK_PROFILE" --progress quiet run --rm --no-deps -T --quiet-pull --name "$prefix-$1" \
      --label "$label.project=$project" --label "$label.scheduler=$scheduler" --label "$label.run=$run" "$1" </dev/null &
    echo $! >"$dir/$1.pid"
    wait $!
    echo $? >"$dir/$1.code"
    mv "$dir/$1.code" "$dir/$1.exit"
  ) &
}

wait_for() {
  for service; do
    until [ -e "$dir/$service.exit" ]; do
      if interrupted; then return 1; fi
      sleep 1
    done
  done
}

succeeded() {
  code=$(cat "$dir/$1.exit")
  if [ "$code" = 0 ]; then return 0; fi
  log "run $run: $1 failed with exit code $code"
  return 1
}

prepare() {
  find "$dir" \( -name '*.pid' -o -name '*.exit' \) -exec rm -f {} +
  prefix=$project-$run-$attempt
  {
    printf 'networks:\n  default: !override {name: "%s", external: true}\n' "$network"
    if [ -n "$persistent_volumes$RUN_VOLUMES" ]; then echo volumes:; fi
    if [ -n "$persistent_volumes" ]; then echo "$persistent_volumes"; fi
    for volume in $RUN_VOLUMES; do external_volume "$volume" "$prefix-$volume"; done
  } >"$dir/override.yaml"
  for volume in $RUN_VOLUMES; do
    docker volume create --label "$label.project=$project" --label "$label.scheduler=$scheduler" \
      --label "$label.run=$run" "$prefix-$volume" >/dev/null || return 1
  done
}

# Returns 1 if the attempt failed and 2 if the run must stop.
try() {
  prepare || return 1
  for service in $INIT_SERVICES; do
    if interrupted; then return 2; fi
    launch "$service"
    if includes "$SIDECAR_SERVICES" "$service"; then continue; fi
    wait_for "$service" || return 2
    succeeded "$service" || return 1
  done
  if interrupted; then return 2; fi
  for service in $MAIN_SERVICES; do launch "$service"; done
  wait_for $MAIN_SERVICES || return 2
  failed=0
  for service in $MAIN_SERVICES; do succeeded "$service" || failed=1; done
  return $failed
}

unfinished() {
  for service in $INIT_SERVICES $MAIN_SERVICES; do
    if [ -e "$dir/$service.pid" ] && ! [ -e "$dir/$service.exit" ]; then echo "$service"; fi
  done
}

await_removal() {
  failures=$((failures + 1))
  [ $failures -ne 3 ] || log "run $run: waiting until its containers and volumes are removed: $error"
  sleep 1
}

clean_up() {
  failures=0
  for service in $SIDECAR_SERVICES; do
    if [ -e "$dir/$service.exit" ]; then succeeded "$service"; fi
  done
  until running=$(docker ps --filter "label=$label.run=$run" --format '{{.Names}}' 2>/dev/null); do
    error="cannot list containers"
    await_removal
  done
  # A client that is still pulling or creating must end first, or its container starts while others stop.
  for service in $(unfinished); do
    echo "$running" | grep -qxF "$prefix-$service" || kill $(cat "$dir/$service.pid") 2>/dev/null
  done
  [ -z "$running" ] || docker stop -t "$GRACE_PERIOD_SECONDS" $running >/dev/null 2>&1
  tries=0
  while :; do
    pending=$(unfinished)
    if ! remove_objects --filter "label=$label.run=$run"; then
      await_removal
      continue
    fi
    if [ -z "$pending" ]; then break; fi
    signal=TERM
    tries=$((tries + 1))
    if [ $tries -gt 5 ]; then signal=KILL; fi
    for service in $pending; do kill -$signal $(cat "$dir/$service.pid") 2>/dev/null; done
    sleep 1
  done
}

run_task() {
  run=$1 dir=$runs/$1
  shift
  # Moving it first keeps a concurrent stop_run from adding a file while the directory is deleted.
  trap 'mv "$dir" "$ended" && rm -rf "$ended/$run"' EXIT
  for previous; do
    while [ -e "$runs/$previous" ]; do sleep 1; done
  done
  started=$(date +%s) timed_out= attempt=0 delay=10
  if ! interrupted; then log "run $run: started"; fi
  while ! interrupted; do
    attempt=$((attempt + 1))
    try
    result=$?
    clean_up
    case $result in
      0)
        log "run $run: succeeded"
        return
        ;;
      2) break ;;
    esac
    if [ "$attempt" -gt "$BACKOFF_LIMIT" ]; then
      log "run $run: failed after $attempt attempt(s)"
      return
    fi
    log "run $run: attempt $attempt failed, retrying in $delay seconds"
    pause $delay || break
    delay=$((delay * 2))
    if [ $delay -gt 360 ]; then delay=360; fi
  done
  if [ -n "$timed_out" ]; then
    log "run $run: failed because it exceeded the timeout of $ACTIVE_DEADLINE_SECONDS seconds"
  else
    log "run $run: stopped because $(cat "$dir/stop")"
  fi
}

stop_run() {
  { echo "$2" >"$runs/$1/stop.new" && mv "$runs/$1/stop.new" "$runs/$1/stop"; } 2>/dev/null
}

includes() {
  case " $1 " in
    *" $2 "*) return 0 ;;
  esac
  return 1
}

due() {
  offset=${ZONE_OFFSETS#*:}
  offset=${offset%% *}
  for change in $ZONE_OFFSETS; do
    if [ "${change%%:*}" -gt "$1" ]; then break; fi
    offset=${change#*:}
  done
  set -- $(date -u -d "@$(($1 + offset))" '+%M %H %d %m %w')
  includes "$MINUTES" "${1#0}" && includes "$HOURS" "${2#0}" && includes "$MONTHS" "${4#0}" || return 1
  if [ "$DAY_MATCH" = all ]; then
    includes "$DAYS" "${3#0}" && includes "$WEEKDAYS" "$5"
  else
    includes "$DAYS" "${3#0}" || includes "$WEEKDAYS" "$5"
  fi
}

start_run() {
  id=$(date -u -d "@$1" +%Y%m%d%H%M)-$(od -An -N2 -tx2 /dev/urandom | tr -d ' ')
  active=$(ls "$runs")
  case $CONCURRENCY_POLICY in
    Allow) active= ;;
    Forbid)
      if [ -n "$active" ]; then
        log "run $id: skipped because run $active has not finished (concurrencyPolicy Forbid)"
        return
      fi
      ;;
    Replace)
      for previous in $active; do
        log "run $id: replaces run $previous"
        stop_run "$previous" "run $id replaces it"
      done
      ;;
  esac
  mkdir "$runs/$id"
  # The extra subshell leaves finished runs to the init process of the container.
  (run_task "$id" $active &)
}

shut_down() {
  trap '' TERM INT
  log "stopping the scheduler of CronJob $CRONJOB"
  for active in $(ls "$runs"); do stop_run "$active" "the scheduler stops"; done
  limit=$(($(date +%s) + GRACE_PERIOD_SECONDS + stop_margin))
  while [ -n "$(ls "$runs")" ]; do
    [ "$(date +%s)" -lt $limit ] || fail "Docker did not remove all tasks in time; the next start removes them"
    sleep 0.2
  done
  exit 0
}

# A restarted Docker daemon can have a new socket file, which only a restart of this container mounts.
check_docker() {
  # In the background, so that a signal interrupts the wait.
  timeout 30 docker version >/dev/null 2>&1 &
  if wait $!; then
    unreachable=0
    return
  fi
  unreachable=$((unreachable + 1))
  if [ $unreachable -lt 5 ]; then return; fi
  fail "Docker has been unreachable through the socket $socket for about 5 minutes; exiting so that Docker restarts this container"
}

trap 'exit 0' TERM INT
rm -rf "$state"
mkdir -p "$runs" "$ended"
connect
identify
link_project
remove_leftovers
busy= stopping= unreachable=0
trap 'stopping=1; [ -n "$busy" ] || shut_down' TERM INT
log "scheduling CronJob $CRONJOB: $SCHEDULE ($TIME_ZONE)"
last=$(($(date +%s) / interval))
while :; do
  sleep $((interval - $(date +%s) % interval)) &
  wait $!
  tick=$(($(date +%s) / interval))
  if [ $tick -eq $last ]; then continue; fi
  last=$tick
  if due $((tick * interval)); then
    busy=1
    start_run $((tick * interval))
    busy=
    [ -z "$stopping" ] || shut_down
  fi
  check_docker
done
`
