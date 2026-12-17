---
id: ADR-0007
title: TDD 공개 심(S1-S6) 및 Phase 1 평가 통과 기준
status: accepted
date: 2026-12-17
---

# ADR-0007: TDD 공개 심(S1-S6) 및 Phase 1 평가 통과 기준

## 맥락
- 메모리 서버의 회귀를 막으려면 내부 구현에 결합된 단위 테스트 대신 실제 파일시스템·SQLite·HTTP/MCP 경계를 검증하는 공개 테스트 심(seam)과 객관적인 리콜·지연시간 기준선이 필요하다.

## 고려한 대안
1. **내부 함수 중심 목(mock) 단위 테스트**: 작성은 빠르지만 리팩터링마다 테스트가 깨지고 실제 파일/SQLite/프로토콜 결함을 놓친다.
2. **공개 경계 6개 심(S1–S6) + LongMemEval 기반 평가 하네스 (채택)**: 내부 리팩터링에 안전하면서도 실제 동작과 지연시간 회귀를 검출한다.

## 결정
1. **확정된 6개 공개 테스트 심**:
   - **S1 (`internal/vault`)**: CRUD, `yaml.Node` 라운드트립, `SOUL.md` 403, 경로 탈출 차단, `supersedes`, `hard_delete`, `.yui-state.json` 워터마크.
   - **S2 (`internal/index`)**: `Rebuild`/`Sync`, CJK trigram FTS5, `sqlite-vec` + 오프라인 폴백 + 차원 변경 비동기 재빌드, 허브 감쇠 그래프, 결정론적 트리거, `<client_context>` 정제, `recall_policy`, 5k 노트 p95 벤치마크.
   - **S3 (`internal/httpapi`)**: 실제 `httptest.Server` + 임시 Vault/SQLite 대상 인증·격리·교차 읽기·JSON 계약.
   - **S4 (`internal/mcpapi`)**: 실제 MCP 클라이언트로 `/mcp` `initialize` → `tools/list` → `tools/call` 5개 툴 검증.
   - **S5 (`integrations/hermes`, `integrations/openclaw`)**: `pytest`/`vitest` + 가짜 HTTP 서버 대상 훅 순서·fail-open 검증.
   - **S6 (`internal/dream`, `eval/`)**: 워터마크 멱등성·`DREAMS.md` 생성 및 프로브/LongMemEval/p95 리포트 검증.
2. **Phase 1 목표 통과선**:
   - 리콜 지연시간 **p95 ≤ 1.0s** (로컬 FTS5+벡터+그래프 기준 목표 <100ms, 리랭커 포함 ≤1.0s)
   - 변경 사실 구버전(stale) 응답 **0건** (`invalid_at` + `supersedes` 강제)
   - 다국어 프로브 및 LongMemEval 5대 역량(추출·멀티세션·시간·업데이트·기권) 서브셋에서 strict/lenient 리콜 분리 리포트.

## 결과
- 내부 모듈 구조 변경 시에도 S1–S6 계약 테스트와 평가 하네스를 통해 동작·성능 회귀를 일관되게 검증할 수 있다.
