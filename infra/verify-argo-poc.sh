#!/usr/bin/env bash
set -euo pipefail
set +x
umask 077


cd "$(dirname "$0")/.."
ns=mine-easy-poc
app=mine-easy
parent=mine-easy-servers
kubeconfig="$HOME/.kube/mine-easy-k3d.yaml"
context=k3d-mine-easy
k() { kubectl --kubeconfig "$kubeconfig" --context "$context" "$@"; }
dest() { k -n "$ns" "$@"; }
argo() { k -n argocd "$@"; }
die() { printf '%s\n' "$*" >&2; exit 1; }

# Pin the endpoint as well as the named context before any cluster writes.
[[ $(k config view --minify -o jsonpath='{.clusters[0].cluster.server}') == https://127.0.0.1:16443 ]] ||
  die 'Expected the dedicated local API at 127.0.0.1:16443'
[[ $(k get nodes -o json | jq -r '.items | map(.metadata.name) | join(",")') == k3d-mine-easy-server-0 ]] ||
  die 'Expected only node k3d-mine-easy-server-0'

work=$(mktemp -d)
namespace_created=
application_created=
forward_pid=
cleanup() {
  local result=$?
  trap - EXIT
  set +e
  if [[ -n $forward_pid ]]; then
    kill "$forward_pid" 2>/dev/null
    wait "$forward_pid" 2>/dev/null
  fi
  if [[ -n $application_created ]]; then
    argo delete application "$app" --ignore-not-found --timeout=60s || result=1
  fi
  if [[ -n $namespace_created ]]; then
    k delete namespace "$ns" --ignore-not-found --timeout=120s || result=1
  fi
  rm -rf "$work"
  exit "$result"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

go build -o "$work/fixture" ./infra/poc
fixture() { "$work/fixture" --kubeconfig "$kubeconfig" --context "$context" "$@"; }

# An existing namespace or Application makes this run fail without adopting it.
existing_app=$(argo get application "$app" --ignore-not-found -o name)
[[ -z $existing_app ]] ||
  die 'Application already exists'
k create namespace "$ns"
namespace_created=1

chart=$(helm show chart infra/poc/chart)
chart_name=$(awk '$1 == "name:" { print $2 }' <<<"$chart")
chart_version=$(awk '$1 == "version:" { print $2 }' <<<"$chart")
helm package infra/poc/chart --destination "$work"
helm repo index "$work"
dest create configmap chart-repo --from-file="$work/index.yaml" --from-file="$work/$chart_name-$chart_version.tgz"
dest create -f - <<YAML
apiVersion: v1
kind: Pod
metadata:
  name: chart-repo
  labels:
    app: chart-repo
spec:
  containers:
    - name: httpd
      image: busybox:1.37.0
      command: [httpd, -f, -p, "8080", -h, /charts]
      ports:
        - containerPort: 8080
      readinessProbe:
        httpGet:
          path: /index.yaml
          port: 8080
      volumeMounts:
        - name: charts
          mountPath: /charts
          readOnly: true
  volumes:
    - name: charts
      configMap:
        name: chart-repo
---
apiVersion: v1
kind: Service
metadata:
  name: chart-repo
spec:
  selector:
    app: chart-repo
  ports:
    - port: 8080
YAML
dest wait --for=condition=Ready pod/chart-repo --timeout=120s

# Bind to an OS-selected loopback port and keep both passwords and tokens out of argv.
kubectl --kubeconfig "$kubeconfig" --context "$context" -n argocd port-forward --address 127.0.0.1 svc/argocd-server :443 >"$work/forward" 2>&1 &
forward_pid=$!
retry() {
  local attempt
  for ((attempt=0; attempt<60; attempt++)); do
    if "$@"; then return 0; fi
    sleep 2
  done
  return 1
}
find_port() {
  port=$(sed -n 's/^Forwarding from 127\.0\.0\.1:\([0-9]*\) -> .*/\1/p' "$work/forward")
  [[ -n $port ]]
}
retry find_port || die 'Argo CD loopback port-forward did not start'
base="https://127.0.0.1:$port/api/v1"
argo get secret argocd-initial-admin-secret -o json |
  jq -ce '{username:"admin",password:(.data.password | @base64d)}' >"$work/login.json"
curl --fail --silent --show-error --insecure --max-time 15 \
  -H 'Content-Type: application/json' --data-binary "@$work/login.json" "$base/session" |
  jq -er '.token | select(type == "string" and length > 0) | "Authorization: Bearer " + .' >"$work/auth"
rm "$work/login.json"
api() {
  curl --fail --silent --show-error --insecure --max-time 15 -H "@$work/auth" "$@"
}

argo create -f - <<YAML
apiVersion: argoproj.io/v1alpha1
kind: Application
metadata:
  name: $app
spec:
  project: default
  source:
    repoURL: http://chart-repo.$ns.svc.cluster.local:8080
    chart: $chart_name
    targetRevision: "$chart_version"
  destination:
    server: https://kubernetes.default.svc
    namespace: $ns
YAML
application_created=1

sync_app() {
  api -H 'Content-Type: application/json' -d '{}' "$base/applications/$app/sync" >/dev/null
  retry synced || die 'Application did not sync'
}
synced() {
  argo get application "$app" -o json |
    jq -e '.operation == null and .status.operationState.phase == "Succeeded" and .status.sync.status == "Synced"' >/dev/null
}
allowed_logs() {
  api "$base/account/can-i/logs/get/default%2F$app" |
    jq -e '.value == "yes"' >/dev/null
}
tree() { api "$base/applications/$app/resource-tree"; }
check_tree() {
  local alpha_running=$1
  tree | jq -e --arg ns "$ns" --arg parent "$parent" --argjson alpha "$alpha_running" '
    def node($kind; $name):
      .nodes[] | select(.namespace == $ns and .kind == $kind and .name == $name);
    def owns($child; $owner):
      any($child.parentRefs[]?; .uid == $owner.uid and .name == $owner.name and .kind == $owner.kind);
    node("ConfigMap"; $parent) as $root |
    node("StatefulSet"; "alpha") as $a |
    node("StatefulSet"; "beta") as $b |
    node("Pod"; "beta-0") as $bp |
    owns($a; $root) and owns($b; $root) and owns($bp; $b) and
      (if $alpha then any(node("Pod"; "alpha-0"); owns(.; $a))
       else isempty(node("Pod"; "alpha-0")) end)
  ' >/dev/null
}
pod_uid() { dest get pod "$1-0" -o jsonpath='{.metadata.uid}'; }
ready() {
  dest get pod "$1-0" --ignore-not-found -o json |
    jq -e 'any(.status.conditions[]?; .type == "Ready" and .status == "True")' >/dev/null
}
absent() {
  local resource
  resource=$(dest get "$1" --ignore-not-found -o name) && [[ -z $resource ]]
}
wait_tree() { retry check_tree "$1" || die 'Expected Argo CD resource tree did not appear'; }
logs() {
  api --get "$base/applications/$app/pods/$1-0/logs" \
    --data-urlencode "namespace=$ns" --data-urlencode 'tailLines=20' |
    jq -er '.result.content | select(type == "string")'
}
snapshot() {
  dest get configmap alpha-settings beta-settings -o json |
    jq -S '[.items[] | {name: .metadata.name, uid: .metadata.uid, data, binaryData}]'
  dest get pvc alpha-world alpha-backup beta-world beta-backup -o json |
    jq -S '[.items[] | {name: .metadata.name, uid: .metadata.uid, volume: .spec.volumeName}]'
}
verify_logs() {
  local map=$1
  logs "$map" >"$work/$map.logs" &&
    grep -E "^map=$map settings=[^ ]+ world=$map-world-[^ ]+ backup=$map-backup-[^ ]+$" \
      "$work/$map.logs" >"$work/$map.data"
}

sync_app
allowed_logs || die 'Authenticated Argo CD identity lacks logs get'
fixture reconcile
for map in alpha beta; do
  retry ready "$map" || die "$map did not become Ready"
  retry verify_logs "$map" || die "Argo CD did not return dummy logs for $map"
  cp "$work/$map.data" "$work/$map.before"
done
wait_tree true
printf '%s\n' 'Verified both Argo CD parent chains and authenticated Pod logs'

alpha_uid=$(pod_uid alpha)
beta_before=$(dest get pod beta-0 -o json | jq -c '[.metadata.uid, .status.containerStatuses[].restartCount]')
fixture stop alpha
retry absent pod/alpha-0 || die 'alpha Pod survived stop'
wait_tree false
fixture start alpha
retry ready alpha || die 'alpha did not restart'
wait_tree true
[[ $(pod_uid alpha) != "$alpha_uid" ]] || die 'alpha Pod UID did not change'
[[ $(dest get pod beta-0 -o json | jq -c '[.metadata.uid, .status.containerStatuses[].restartCount]') == "$beta_before" ]] ||
  die 'beta Pod changed during alpha stop/start'
retry verify_logs alpha || die 'alpha logs were unavailable after start'
cmp -s "$work/alpha.before" "$work/alpha.data" || die 'alpha data changed during stop/start'
printf '%s\n' 'Verified alpha stop/start and unchanged beta Pod'

old_parent=$(dest get cm "$parent" -o jsonpath='{.metadata.uid}')
for map in alpha beta; do
  retry verify_logs "$map" || die "Missing pre-recovery logs for $map"
  cp "$work/$map.data" "$work/$map.before"
  pod_uid "$map" >"$work/$map.uid"
done
snapshot >"$work/retained.before"
dest delete cm "$parent" --cascade=foreground --wait=true --timeout=120s
for map in alpha beta; do
  retry absent "statefulset/$map" || die "$map StatefulSet survived parent deletion"
  retry absent "pod/$map-0" || die "$map Pod survived parent deletion"
done
snapshot >"$work/retained.gc"
cmp -s "$work/retained.before" "$work/retained.gc" || die 'Settings or PVCs changed during garbage collection'

sync_app
new_parent=$(dest get cm "$parent" -o jsonpath='{.metadata.uid}')
[[ -n $new_parent && $new_parent != "$old_parent" ]] || die 'Expected a new parent UID'
fixture reconcile
for map in alpha beta; do
  retry ready "$map" || die "$map did not recover"
  [[ $(pod_uid "$map") != "$(cat "$work/$map.uid")" ]] || die "$map Pod UID did not change"
  dest get statefulset "$map" -o json |
    jq -e --arg uid "$new_parent" --arg name "$parent" '
      any(.metadata.ownerReferences[]; .uid == $uid and .name == $name and .kind == "ConfigMap")
    ' >/dev/null
  retry verify_logs "$map" || die "Missing recovered logs for $map"
  cmp -s "$work/$map.before" "$work/$map.data" || die "$map settings or PVC data changed during recovery"
done
wait_tree true
snapshot >"$work/retained.after"
cmp -s "$work/retained.before" "$work/retained.after" || die 'Settings or PVCs changed during reconciliation'
printf '%s\n' 'Verified garbage collection, new owner UID, and retained settings and PVC data for alpha and beta'

source infra/verify-game-logs.sh
verify_game_logs
