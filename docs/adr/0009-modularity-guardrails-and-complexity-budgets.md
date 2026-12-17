---
id: ADR-0009
title: 모듈화 가드레일(파일 450줄 래칫·함수 길이/인지복잡도 제한) 및 확장 CI 게이트
status: accepted
date: 2026-12-17
---

# ADR-0009: 모듈화 가드레일(파일 450줄 래칫·함수 길이/인지복잡도 제한) 및 확장 CI 게이트

## 맥락
- Phase 1 구현 직후 프로덕션 파일 크기와 함수 인지복잡도를 실측한 결과 `internal/vault/store.go`(1,094줄), `internal/index/store.go`(953줄), `internal/index/recall.go`(800줄, `Recall()` 단일 함수 284줄·인지복잡도 188), `internal/index/schema.go`(516줄), `internal/service/service.go`(461줄) 등 대형 파일·함수가 누적되어 있었다.
- Go 공식 코드 구성 가이드(`go.dev/blog/organizing-go-code`)와 Ousterhout의 Deep Modules 원칙은 새 패키지를 남발하지 않고 **같은 패키지 안에서 응집된 관심사별로 파일을 분할**할 것을 권장한다.
- 또한 `eval/`, `integrations/hermes/`, `integrations/openclaw/`, `charts/yui-memory/`가 로컬 검증에는 존재하지만 GitHub Actions CI 워크플로에 누락되어 있었다.

## 대안
1. **문서 권고만 유지**: `AGENTS.md`에만 권장 줄 수를 적고 CI 강제를 두지 않음 → 에이전트/기여자가 기존 대형 파일에 계속 덧붙이는 회귀를 막을 수 없음.
2. **가드레일 먼저 머지 후 리팩터링 (채택)**: 자가-조임(self-tightening) 래칫 allowlist 기반 파일 크기 검사, `golangci-lint` `funlen`/`gocognit` 상한, 그리고 Python/TS/Helm CI 잡을 먼저 `main`에 고정한 뒤, 살아있는 가드레일 아래에서 패키지별 리팩터링을 병렬 진행해 예외 목록을 0으로 비운다.

## 결정
1. **파일 크기 상한 (`hack/check-file-size.sh`, 자가 테스트 `hack/test-check-file-size.sh`)**:
   - 추적되는 프로덕션 소스(`cmd/*.go`, `internal/*.go`, `eval/*.py`, `integrations/*.py`, `integrations/*.ts`; 테스트 파일 및 `vitest.config.ts`·`conftest.py`·`*.d.ts` 제외)는 **최대 450줄**을 상한으로 한다(목표 150–350줄).
   - 기존 초과 파일 5개는 `hack/file-size-allowlist.txt`에 현 줄 수로 등록하되, **증가 시 실패·감소 시 상한 축소 요구·`MAX_LINES` 이하 도달 시 항목 삭제 요구**로 동작하는 자가-조임 래칫을 적용한다.
2. **함수 길이 및 인지복잡도 상한 (`.golangci.yml` v2)**:
   - `funlen`: `lines: 80`, `statements: 55`, `ignore-comments: true`.
   - `gocognit`: `min-complexity: 25`.
   - `_test.go`는 제외하며, 기존 초과 파일 8개는 후속 리팩터링 PR에서 순차 제거할 임시 예외로만 등록한다.
3. **패키지 내부 관심사 분할 원칙 (`AGENTS.md`, `CONTRIBUTING.md`)**:
   - 단일 타입이나 얕은 pass-through 래퍼를 위해 새 Go 패키지를 만들지 않는다.
   - `cmd/yui-memory/main.go`는 순수 와이어링만 담당하고 비즈니스 루프를 두지 않는다.
4. **CI 워크플로 확장 (`.github/workflows/ci.yml`)**:
   - `verify` 잡에 `check-file-size.sh` 및 `test-check-file-size.sh`를 추가하고, `eval-python`, `hermes-python`, `openclaw-ts`, `helm` 잡을 CI에 편입한다.

## 결과
- 신규 코드와 리팩터링 코드 모두 450줄/80줄·55구문/인지복잡도 25 이하를 자동 강제받는다.
- 후속 3개 병렬 리팩터링 PR 머지가 끝나면 `hack/file-size-allowlist.txt`와 `.golangci.yml`의 임시 예외 블록은 0건으로 완전히 비워진다.
