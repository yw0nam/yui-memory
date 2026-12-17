---
id: ADR-0006
title: Hermes·OpenClaw 공용 HTTP REST 및 Streamable HTTP MCP 5-Tool 계약
status: accepted
date: 2026-12-17
---

# ADR-0006: Hermes·OpenClaw 공용 HTTP REST 및 Streamable HTTP MCP 5-Tool 계약

## 맥락
- Hermes는 Python `MemoryProvider` 인터페이스(`system_prompt_block`, `prefetch`, `sync_turn`, `get_tool_schemas`, `handle_tool_call`), OpenClaw는 TypeScript `kind: "memory"` 플러그인(`before_prompt_build`, `agent_end`, `api.registerTool`)을 사용한다.
- 메모리 관련 MCP/플러그인 툴이 중복·난립하면 에이전트가 툴 선택에 실패해 실제 리콜 호출률이 급감하는 문제가 발생한다.

## 고려한 대안
1. **에이전트별 전용 프로토콜 분리**: 각 런타임에 맞춘 별도 서버 엔드포인트를 두면 계약이 이원화되고 유지보수 비용이 증가한다.
2. **대규모 세분화 MCP 툴셋(15~20개 이상)**: 기능별 세밀 제어는 가능하나 LLM의 툴 선택 오류와 컨텍스트 오버헤드가 커진다.
3. **공용 REST `/v1/*` + 최소 5-Tool Streamable HTTP MCP `/mcp` + 얇은 어댑터 (채택)**: 계약을 단일화하고 툴 분산을 방지한다.

## 결정
1. **단일 HTTP 서버 + 2개 전송 계층**:
   - **REST `/v1/*`** (Go 1.22+ 표준 `ServeMux`):
     - `GET /livez`, `GET /readyz` (k3s 프로브)
     - `POST /v1/recall` (자동 프리페치 + 명시적 리콜 통합)
     - `POST /v1/notes`, `GET /v1/notes/{id}`, `PATCH /v1/notes/{id}`, `DELETE /v1/notes/{id}` (기본 소프트 무효화, `?hard_delete=true` 명시 시 삭제)
     - `POST /v1/dream`, `GET/PUT /v1/watermarks/{source}`, `POST /v1/index/rebuild`
   - **Streamable HTTP MCP `/mcp`** (공식 `modelcontextprotocol/go-sdk`, `Stateless: true`): 정확히 **5개 툴**만 노출해 툴 분산을 방지한다 — `memory_recall`, `memory_read`, `memory_write`, `memory_update`, `memory_forget`.
2. **공통 인증 미들웨어**: `/v1/*`와 `/mcp` 모두 `X-API-Key`(및 `Authorization: Bearer` 별칭)로 `Principal`을 주입한다.
3. **얇은 백엔드 어댑터 원칙**: `integrations/hermes/`(Python)와 `integrations/openclaw/`(TypeScript)는 비즈니스 로직 없이 REST/MCP 호출만 담당하며, 자동 턴 훅(`prefetch`/`before_prompt_build`)은 짧은 타임아웃(≤800ms)과 **fail-open**(서버 장애 시 대화를 막지 않음)을 강제한다.

## 결과
- 백엔드 에이전트를 Hermes에서 OpenClaw로 교체하거나 병행해도 메모리 서버와 Vault는 변경할 필요가 없다.
