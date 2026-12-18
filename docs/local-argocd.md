# mine-easy 로컬 Argo CD

Argo CD v3.6.7 non-HA를 전용 k3s의 `argocd` 네임스페이스에 설치한다. 먼저 [로컬 k3s 안내](local-k3s.md)의 `kme` 함수를 등록한다.

## 설치

```sh
kme create namespace argocd --dry-run=client -o yaml | kme apply -f -
kme apply -n argocd --server-side --force-conflicts \
  -f https://raw.githubusercontent.com/argoproj/argo-cd/v3.6.7/manifests/install.yaml
```

## UI 열기

아래 명령을 실행하는 터미널을 열어 둔 채 브라우저에서 <https://127.0.0.1:18080>을 연다. 기본 설치의 자체 서명 인증서는 이 로컬 주소에서 브라우저 확인이 필요하다. 서버 Service는 ClusterIP다.

```sh
kme -n argocd port-forward --address 127.0.0.1 svc/argocd-server 18080:443
```

초기 사용자 이름은 `admin`이다. 초기 비밀번호가 필요하면 별도 로컬 터미널에서 아래 명령으로 macOS 클립보드에 복사한다. 로그인에 사용한 뒤 클립보드를 비운다. 이미 초기 비밀번호를 교체했다면 현재 비밀번호를 사용한다.

```sh
kme -n argocd get secret argocd-initial-admin-secret -o jsonpath='{.data.password}' |
  base64 -D | pbcopy
# 로그인 후
printf '' | pbcopy
```

## 확인

```sh
kme -n argocd rollout status deployment --timeout=360s
kme -n argocd rollout status statefulset/argocd-application-controller --timeout=360s
kme -n argocd get pods
kme -n argocd get svc argocd-server
kme -n argocd get applications.argoproj.io
# 포트포워딩을 실행한 상태에서 확인한다.
curl -fksS https://127.0.0.1:18080/healthz
curl -fksS https://127.0.0.1:18080/api/version | jq -r .Version
```

후속 개발의 Argo CD 클러스터 대상은 `https://kubernetes.default.svc`다. 초기 설치 직후에는 Application이 비어 있다.

## 설치 검증 결과

Deployment 6개와 Application Controller StatefulSet의 롤아웃이 완료되었다. Pod 7개 모두 `1/1 Running`, 재시작 0회였다. 포트포워딩은 `127.0.0.1:18080`에서만 수신했다. UI의 `/`, `/healthz`, `/api/version`은 HTTP 200을 반환했고 API 버전은 `v3.6.7`이었다. 관리자 세션 발급과 발급된 토큰을 사용한 Application 목록 조회도 HTTP 200이었으며 Application은 0개였다.
