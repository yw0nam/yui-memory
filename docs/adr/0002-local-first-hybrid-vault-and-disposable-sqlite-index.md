---
id: ADR-0002
title: Local-First Hybrid (Obsidian Markdown 원천 + 폐기형 SQLite 인덱스)
status: accepted
date: 2026-12-17
---

# ADR-0002: Local-First Hybrid (Obsidian Markdown 원천 + 폐기형 SQLite 인덱스)

## 맥락
- 컴패니언 메모리 초기 구축 단계에서는 에이전트가 기억을 부적절한 위치나 표현으로 기록할 수 있어, Markdown/Obsidian 환경에서 직접 열어보고 편집·정리할 수 있는 투명한 저장소가 필요하다.
- 반면 순수 Markdown + `grep`/`obsidian-cli`만 사용하면 수백 개 노트를 넘는 순간 의미 검색 누락·시간축 충돌·멀티홉 단절로 성능이 급락하며, `obsidian-cli`는 데스크톱 앱 실행이 필수라 헤드리스 서버/k3s 환경에 부적합하다.

## 고려한 대안
1. **순수 Markdown + `obsidian-cli`/grep**: 스케일·의미 검색·시간축 한계가 크고 헤드리스 서버 환경에 부적합하다.
2. **SQLite/Postgres DB 단일 원천 + 단방향 Markdown Export**: 서버 구현은 단순하지만 Obsidian에서 직접 편집한 내용이 다음 export에 덮어씌워진다.
3. **Local-First Hybrid (채택)**: Obsidian 호환 Markdown Vault를 유일한 진실 원천으로 직접 파일 I/O하고, `<DATA_DIR>/index.db`에 언제든 재빌드 가능한 폐기형 SQLite 인덱스를 유지한다.

## 결정
- **`<VAULT_ROOT>/<character>/` Markdown 파일이 유일한 진실 원천(Source of Truth)**이며, 런타임은 데스크톱 앱 없이 직접 파일 I/O로 동작한다.
- **`<DATA_DIR>/index.db`는 100% 폐기 가능한 파생 인덱스**다(`FTS5` + `modernc.org/sqlite/vec` + `[[wikilink]]` 엣지 + 결정론적 트리거 + `file_state`). 삭제해도 Vault에서 완전히 재빌드된다.
- 성찰 워터마크 원본은 `index.db`가 아니라 `<VAULT_ROOT>/<character>/.yui-state.json`에 저장해 `index.db` 폐기 시 성찰 중복이 발생하지 않도록 한다.
- 임베딩(OpenAI 호환)과 리랭커(Cohere 호환)는 **Pluggable Provider**로 분리하고, 미설정·오프라인·CI 환경에서는 `FTS5 + 그래프 + 트리거`만으로 graceful fallback 동작한다.
- 임베더 모델/차원 변경 시 FTS5+그래프로 무중단 서빙하면서 백그라운드 비동기 재임베딩을 수행한다.

## 결과
- Obsidian에서 자유롭게 노트를 열람·편집·링크할 수 있고, YAML 프론트매터는 `yaml.Node` 라운드트립으로 커스텀 속성(`aliases`, `cssclasses` 등)을 보존한다.
- 리콜 지연시간을 로컬 인덱스 기반으로 단축해 p95 ≤ 1.0s 목표를 달성할 수 있다.
