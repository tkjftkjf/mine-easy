# Argo CD 맵 리소스 PoC

Argo CD Application의 Helm 경로는 `infra/poc/chart`, 대상 네임스페이스는 `mine-easy-poc`이다. 차트는 부모 ConfigMap `mine-easy-servers`를 생성한다. Application 동기화 후 저장소 루트에서 다음 CLI를 실행한다.

```sh
go run ./infra/poc --kubeconfig "$HOME/.kube/mine-easy-k3d.yaml" reconcile
go run ./infra/poc --kubeconfig "$HOME/.kube/mine-easy-k3d.yaml" stop alpha
go run ./infra/poc --kubeconfig "$HOME/.kube/mine-easy-k3d.yaml" start alpha
```

`--context` 기본값은 `k3d-mine-easy`다. 옵션은 명령 앞에 둔다. 첫 reconcile은 alpha와 beta를 실행하고, 다음 reconcile부터는 맵별 설정 ConfigMap의 `enabled` 값을 따른다. `stop`과 `start`는 지정한 맵의 설정을 먼저 저장한 뒤 해당 맵만 조정한다. CLI는 Kubernetes API 반영 후 종료하며 Pod가 준비될 때까지 기다리지 않는다. PVC는 클러스터의 기본 StorageClass를 사용한다.

Argo CD에서 `mine-easy-servers → alpha → alpha-0`과 `mine-easy-servers → beta → beta-0`을 확인한다. 컨테이너 로그에는 맵 이름과 `settings`, `world`, `backup` 값이 표시된다. PVC 마커에는 최초 기록한 Pod UID가 포함되므로 재기동이나 복구 전후 같은 값인지 대조할 수 있다.

복구를 확인할 때는 먼저 부모 ConfigMap 삭제 전파로 StatefulSet이 제거될 때까지 기다린다. Application을 다시 동기화한 뒤 `reconcile`을 실행한다. 이때 CLI가 새 부모 UID를 조회한다. 각 맵의 `<맵>-settings` ConfigMap과 `<맵>-world`, `<맵>-backup` PVC는 그대로 남으며, 실행 중인 맵의 새 Pod 로그에서 기존 마커를 확인할 수 있다.

## 자동 검증

Go, Helm, kubectl, jq, curl이 있는 환경에서 저장소 루트에서 실행한다. [로컬 k3s](../../docs/local-k3s.md)와 [Argo CD](../../docs/local-argocd.md)의 전용 클러스터 및 초기 관리자 인증을 사용한다. 기존 동명 Application이나 네임스페이스가 있으면 중단한다.

```sh
bash infra/verify-argo-poc.sh
```

클러스터 내부에 임시 Helm 저장소를 띄워 Argo CD가 차트를 동기화하도록 한다. 관리자 계정의 로그 읽기 권한과 리소스 트리, BusyBox 마커 로그, 개별 중지와 재시작, 부모 재생성 후 복구를 검사한다. 이 단계에서 비교하는 값은 테스트용 파일이며 Minecraft 월드의 무결성을 검사하지 않는다.

[Minecraft EULA](https://aka.ms/MinecraftEULA)에 동의한 경우에만 아래 명령으로 실제 서버 로그 검사까지 실행한다.

```sh
MINE_EASY_VERIFY_GAME_LOGS=1 bash infra/verify-argo-poc.sh
```

복구 검사가 끝난 뒤 두 Pod를 Vanilla 1.21.4로 교체한다. Argo CD API에서 각 Pod의 고유 월드 이름과 기동 완료 메시지를 순서대로 확인한다. 외부 게임 포트를 열지 않는다. 종료 시 이번 실행에서 생성한 Application과 임시 네임스페이스를 삭제하므로 테스트 월드도 사라진다.
