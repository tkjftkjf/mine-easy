#!/bin/bash
set -euo pipefail
k() { kubectl --kubeconfig "$HOME/.kube/mine-easy-k3d.yaml" --context k3d-mine-easy "$@"; }
k wait --for=condition=Ready node/k3d-mine-easy-server-0 --timeout=180s
k get nodes
k get storageclass
k create namespace mine-easy-storage-check
trap 'k delete namespace mine-easy-storage-check --wait=true --timeout=120s' EXIT
ns=mine-easy-storage-check
k -n "$ns" apply -f - <<'YAML'
apiVersion: v1
kind: PersistentVolumeClaim
metadata:
  name: check
spec:
  storageClassName: local-path
  accessModes: [ReadWriteOnce]
  resources:
    requests:
      storage: 64Mi
YAML
run_pod() {
  k -n "$ns" apply -f - <<YAML
apiVersion: v1
kind: Pod
metadata:
  name: $1
spec:
  restartPolicy: Never
  containers:
    - name: check
      image: busybox:1.37.0
      command:
        - sh
        - -ec
        - >-
          $2
      volumeMounts:
        - name: check
          mountPath: /data
  volumes:
    - name: check
      persistentVolumeClaim:
        claimName: check
YAML
  k -n "$ns" wait --for=jsonpath='{.status.phase}'=Succeeded "pod/$1" --timeout=180s
}
run_pod writer 'echo mine-easy-storage-ok > /data/probe'
k -n "$ns" get pvc check
pv=$(k -n "$ns" get pvc check -o jsonpath='{.spec.volumeName}')
k -n "$ns" delete pod writer
run_pod reader 'test "$(cat /data/probe)" = mine-easy-storage-ok && cat /data/probe'
k -n "$ns" logs reader
k -n "$ns" delete pod reader
k -n "$ns" delete pvc check
k wait --for=delete "pv/$pv" --timeout=120s
