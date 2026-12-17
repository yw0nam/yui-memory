---
id: ADR-0001
title: 컴패니언 메모리 전용 스코프 및 백엔드 중립 Go 서버 채택
status: accepted
date: 2026-12-17
---

# ADR-0001: 컴패니언 메모리 전용 스코프 및 백엔드 중립 Go 서버 채택

## 맥락
- 기존 외부 메모리 구성은 높은 리콜 지연(p95 4초대), 허브 엔티티 오염, 배치 크론 장애 시 장기간 기억 공백, 불투명한 DB 저장이라는 구조적 한계가 있었다.
- 컴패니언 백엔드는 **Hermes Agent**(Python)와 **OpenClaw**(TypeScript) 두 런타임을 모두 지원해야 하므로, 특정 에이전트 런타임에 종속되지 않는 독립 메모리 서버가 필요하다.

## 고려한 대안
1. **Python 코어 라이브러리 + 에이전트 내장 플러그인**: Hermes와 언어는 같지만 OpenClaw 연동을 위해 별도 브리지가 필요하고 단일 바이너리/k3s 배포 및 레이턴시 면에서 불리하다.
2. **Rust (`rmcp` + `rusqlite` + `sqlite-vec` FFI)**: 런타임 성능은 높으나 CGO/FFI 교차 컴파일과 빌드-수정 루프가 무겁다.
3. **Go 단일 바이너리 서버 (채택)**: `modernc.org/sqlite/vec`로 CGO 없이 `sqlite-vec`를 정적 내장하고, 공식 `modelcontextprotocol/go-sdk` v1.x와 distroless 단일 바이너리(`CGO_ENABLED=0`)로 Docker/k3s 배포와 개발 속도를 모두 확보할 수 있다.

## 결정
- `yui-memory`는 컴패니언 장기 기억 전용 백엔드 중립 서버로 설계한다.
- 코어 서버는 **Go 단일 정적 바이너리(`CGO_ENABLED=0`)**로 구현해 Docker 및 k3s 환경에 배포한다.
- Hermes Agent(`integrations/hermes/`)와 OpenClaw(`integrations/openclaw/`)는 서버의 HTTP REST + MCP API만 호출하는 얇은 플러그인 어댑터로 유지한다.

## 결과
- 백엔드 에이전트(Hermes, OpenClaw)가 동일한 메모리 엔진과 Vault를 공유한다.
- `internal/`은 `model → (config,policy,sanitize) → (vault,index,watcher,embed,rerank) → (service,dream) → (httpapi,mcpapi) → cmd` 단방향 DAG로 유지하며 `.golangci.yml` `depguard`와 `internal/arch_test.go`로 강제한다.
