---
id: ADR-0012
title: 태그 기반 릴리스 파이프라인과 버전 출처
status: accepted
date: 2026-12-23
---

# ADR-0012: 태그 기반 릴리스 파이프라인과 버전 출처

## 맥락
- Helm Chart와 README는 `ghcr.io/yw0nam/yui-memory` 이미지를 가리키지만, 이미지를 빌드해 올리는 워크플로가 없었다.
- 버전 문자열이 Chart, Hermes 플러그인, OpenClaw 플러그인의 파일 여러 개에 따로 적혀 있고, 서로 어긋나도 알려주는 검사가 없었다.
- 실행 파일은 자신의 버전을 알려주지 못했고 MCP `serverInfo`는 항상 `1.0.0`이었다.
- `Dockerfile`은 `amd64`만 빌드했고, `ENTRYPOINT`에 `serve`가 들어 있어 `docker run IMAGE reindex`가 `serve reindex`로 실행되었다.

## 고려한 대안
1. **릴리스 시작 조건**: 태그 푸시, 수동 실행, GitHub Release 게시. 조사한 공개 Go 서버 7개 중 6개(memos, headscale, ntfy, dex, miniflux, Reloader)가 태그 푸시를 쓰고, oauth2-proxy는 릴리스 PR 병합으로 시작한다.
2. **버전 출처**: `VERSION` 파일에서 생성하는 방식은 생성기와 드리프트 검사가 모두 필요하다. Helm, Hermes, OpenClaw는 커밋된 정적 매니페스트를 읽으므로 검사 하나로 충분하다.
3. **실행 파일 버전**: `runtime/debug.ReadBuildInfo`는 Docker 빌드 컨텍스트에 `.git`이 없어 `(devel)`만 반환한다.
4. **멀티 아키텍처**: QEMU 에뮬레이션은 네이티브 빌드보다 느리다. `CGO_ENABLED=0`이고 최종 스테이지에서 실행하는 명령이 없으므로 Docker 문서의 교차 컴파일 방식으로 충분하다.
5. **goreleaser, 바이너리 배포, Chart의 OCI 배포, `actions/attest`**: 문서화된 설치 경로가 이미지, 저장소의 Chart, 소스 빌드뿐이라 제외한다. 이미지 provenance는 `docker/build-push-action`이 기본으로 붙인다.

## 결정
1. `v*` 태그를 푸시하면 `.github/workflows/release.yml`이 `linux/amd64`, `linux/arm64` 이미지를 GHCR에 올리고, 이어서 별도 작업이 GitHub Release를 만든다. 두 작업은 필요한 쓰기 권한만 가지며, Release가 이미 있으면 건너뛰어 같은 태그로 다시 실행할 수 있다.
2. `scripts/ci/check-release-version.sh`가 태그와 배포 대상 버전 파일을 비교한다. `make verify`에서도 실행해 태그를 만들기 전에 드리프트를 잡는다. 배포하지 않는 `eval/`은 제외한다.
3. Chart의 `image.tag` 기본값은 `Chart.AppVersion`이다.
4. 실행 파일 버전은 `-ldflags "-X main.version=..."`로 넣고, `--version`과 MCP `serverInfo`가 이를 알린다.
5. 이미지는 `ENTRYPOINT ["yui-memory"]`와 `CMD ["serve"]`를 쓴다.
6. 쓰기 권한을 가진 `release.yml`의 액션은 커밋 SHA로 고정하고, 읽기 전용인 `ci.yml`은 메이저 태그를 유지한다.

## 결과
- **장점**: 태그 하나로 이미지와 Release가 같은 버전으로 나오고, 버전이 어긋나면 이미지를 올리기 전에 멈춘다.
- **트레이드오프**: 버전을 올릴 때 여러 파일을 함께 고쳐야 한다. SHA로 고정한 액션은 직접 갱신해야 한다. 이미지 빌드에는 BuildKit(Docker Engine 23.0부터 기본)이 필요하다. GHCR 패키지의 공개 여부는 저장소와 별개라 첫 배포 뒤 따로 설정해야 한다.
