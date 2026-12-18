#!/usr/bin/env bash
# Source this file and call verify_game_logs after dummy recovery,
# before the parent EXIT trap removes the temporary Application and namespace.
# Set MINE_EASY_VERIFY_GAME_LOGS=1 only for the dedicated local PoC. This opts
# into accepting the Minecraft EULA and writing a new level to each world PVC.
# Do not reconcile the dummy fixture again before cleanup.
#
# Uses the parent script's authenticated api helper and dedicated cluster checks.
verify_game_logs() (
  set +x
  set -uo pipefail
  [[ ${MINE_EASY_VERIFY_GAME_LOGS:-} == 1 ]] || return 0
  umask 077

  game_fail() { printf 'Minecraft log verification: %s\n' "$*" >&2; exit 1; }

  local image=itzg/minecraft-server:java25
  local map other level old_uid new_uid set_json patch logs deadline verified run_id
  game_argo_logs() {
    api --get --data-urlencode "namespace=$ns" --data-urlencode 'container=map' \
      --data-urlencode 'tailLines=1000' "$base/applications/$app/pods/$1-0/logs" |
      jq -er '.result.content | select(type == "string")'
  }

  run_id="$(date +%s)-$RANDOM-$RANDOM"
  local -a old_uids=()
  for map in alpha beta; do
    old_uid=$(pod_uid "$map") || game_fail "Could not read $map Pod UID"
    [[ -n $old_uid ]] || game_fail "Missing $map Pod UID"
    old_uids+=("$old_uid")

    level="poc-$map-$run_id"
    set_json=$(dest get statefulset "$map" -o json) || game_fail "Could not read $map StatefulSet"
    patch=$(jq -ce --arg map "$map" --arg image "$image" --arg level "$level" '
      select(.spec.replicas == 1 and
        (.spec.template.spec.containers | length == 1 and
          .[0].name == "map" and .[0].image == "busybox:1.37.0") and
        any(.spec.template.spec.volumes[]; .name == "world" and
          .persistentVolumeClaim.claimName == ($map + "-world"))) |
      [
        {op: "test", path: "/metadata/resourceVersion", value: .metadata.resourceVersion},
        {op: "replace", path: "/spec/template/spec/containers/0", value: {
          name: "map", image: $image,
          env: ({EULA: "TRUE", TYPE: "VANILLA", VERSION: "26.4.1", MEMORY: "768M",
            VIEW_DISTANCE: "3", SIMULATION_DISTANCE: "3", ENABLE_RCON: "false"}
            + {LEVEL: $level} | to_entries | map({name: .key, value: .value})),
          volumeMounts: [{name: "world", mountPath: "/data"}]
        }}
      ]
    ' <<<"$set_json") || game_fail "Unexpected $map dummy StatefulSet layout"
    dest patch statefulset "$map" --type=json --patch "$patch" >/dev/null ||
      game_fail "Could not patch $map StatefulSet"
  done

  local index=0
  for map in alpha beta; do
    dest rollout status "statefulset/$map" --timeout=300s >/dev/null ||
      game_fail "$map StatefulSet rollout failed"
    new_uid=$(pod_uid "$map") || game_fail "Could not read $map replacement Pod UID"
    [[ -n $new_uid && $new_uid != "${old_uids[$index]}" ]] ||
      game_fail "$map Pod UID did not change"
    index=$((index + 1))

    other=alpha
    [[ $map == alpha ]] && other=beta
    level="poc-$map-$run_id"
    deadline=$((SECONDS + 300))
    verified=
    while ((SECONDS < deadline)); do
      if logs=$(game_argo_logs "$map" 2>/dev/null); then
        if [[ $logs == *"poc-$other-$run_id"* ]]; then
          game_fail "Argo CD returned $other level in $map Pod logs"
        fi
        if awk -v expected="Preparing level \"$level\"" '
          index($0, expected) { prepared = 1 }
          prepared && /Done \([0-9.]+s\)! For help, type "help"/ { done = 1 }
          END { exit !done }
        ' <<<"$logs"; then
          verified=1
          break
        fi
      fi
      sleep 2
    done
    [[ $verified == 1 ]] || game_fail "Missing level and Done startup in Argo CD logs for $map"
    [[ $(pod_uid "$map") == "$new_uid" ]] ||
      game_fail "$map Pod was replaced during log verification"
    printf 'Verified Argo CD Minecraft startup logs for %s (%s)\n' "$map" "$level"
  done
)
