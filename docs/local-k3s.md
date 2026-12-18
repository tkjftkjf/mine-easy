# mine-easy 로컬 k3s

Apple Silicon의 OrbStack Docker에서 k3d v5.8.3과 k3s v1.34.13+k3s1을 사용한다. 전용 클러스터 이름은 `mine-easy`이고 서버 노드 1개를 사용한다. Kubernetes API의 호스트 포트는 `127.0.0.1:16443`이다. Traefik과 local-path provisioner는 k3s 기본 구성으로 두며 호스트에 앱 포트를 게시하지 않는다.

## 새로 설치

OrbStack을 실행하고 Docker CLI와 kubectl을 준비한다. 실측한 kubectl은 v1.33.9다. 아래는 클러스터와 kubeconfig가 아직 없는 경우에 실행한다.

```sh
(
  set -eu
  mkdir -p "$HOME/.local/bin" "$HOME/.kube"
  k3d="$HOME/.local/bin/k3d-v5.8.3"
  curl -fsSL https://github.com/k3d-io/k3d/releases/download/v5.8.3/k3d-darwin-arm64 -o "$k3d"
  chmod 755 "$k3d"
  export DOCKER_HOST="unix://$HOME/.orbstack/run/docker.sock"
  kubeconfig="$HOME/.kube/mine-easy-k3d.yaml"
  test ! -e "$kubeconfig"
  "$k3d" cluster create mine-easy \
    --image rancher/k3s:v1.34.13-k3s1 \
    --api-port 127.0.0.1:16443 \
    --kubeconfig-update-default=false --kubeconfig-switch-context=false \
    --timeout 180s
  umask 077
  "$k3d" kubeconfig get mine-easy > "$kubeconfig"
)
```

## 기존 환경 사용과 검증

후속 세션에서는 아래 함수로 전용 kubeconfig와 context를 명시한다. kubeconfig는 클러스터 관리자 인증정보를 포함하므로 파일 권한을 `0600`으로 유지한다.

```sh
kme() {
  kubectl --kubeconfig "$HOME/.kube/mine-easy-k3d.yaml" --context k3d-mine-easy "$@"
}
kme get --raw /readyz
kme get nodes
kme get storageclass
docker --context orbstack port k3d-mine-easy-serverlb
bash infra/verify-local-storage.sh
```

스토리지 검증은 전용 임시 네임스페이스에 64Mi PVC를 만들고 첫 Pod에서 쓴 값을 두 번째 Pod에서 읽는다. 검증 PVC와 PV를 삭제한 후 네임스페이스를 정리한다. 기본 `local-path` 클래스는 `ReadWriteOnce`, `WaitForFirstConsumer`, `Delete`를 사용한다. 데이터는 단일 노드의 로컬 스토리지에 의존한다.

클러스터가 정지된 경우 아래 명령으로 시작한다.

```sh
DOCKER_HOST="unix://$HOME/.orbstack/run/docker.sock" \
  "$HOME/.local/bin/k3d-v5.8.3" cluster start mine-easy
```

## 설치 검증 결과

`k3d-mine-easy-server-0`은 `Ready`, API의 `/readyz`는 `ok`를 반환했다. Docker에서 확인한 게시 포트는 `127.0.0.1:16443`이었다. 64Mi PVC가 `Bound` 상태가 되었고 두 번째 Pod에서 `mine-easy-storage-ok`를 읽었다. 검증용 PV와 네임스페이스는 삭제되었다. 기본 kubectl context는 `orbstack`이었으며 설치 전후 기본 kubeconfig의 파일 해시가 같았다.
