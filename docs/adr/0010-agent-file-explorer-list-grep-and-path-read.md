---
id: ADR-0010
title: 에이전트 파일탐색기 경로(list·grep·path 기반 read 및 backlinks) 확장
status: accepted
date: 2026-12-18
amends: ADR-0006
---

# ADR-0010: 에이전트 파일탐색기 경로(list·grep·path 기반 read 및 backlinks) 확장

## 맥락
- ADR-0006은 도구 분산을 막기 위해 MCP/플러그인 계약을 5개 도구(`memory_recall`, `memory_read`, `memory_write`, `memory_update`, `memory_forget`)로 제한했다.
- 실사용 관찰 결과, 자동/의미 검색(`memory_recall`)만으로는 에이전트가 평소 파일시스템을 탐색하듯 수행하는 4단계 워크플로우(폴더 구조 파악 → 정확한 문자열·정규식·`[[wikilink]]` 역추적 → 경로·줄 범위 기반 선별 읽기 → 연결 따라가기)를 수행할 수 없다.
- 특히 `memory_read`가 ULID(`id`) 중심이고, 폴더 목록 조회(`ls`/`glob`)와 리터럴/정규식 검색(`grep`) 경로가 없어 고유명사·정확한 약속 문구·특정 카테고리 브라우징 시 리콜 편차가 발생한다.
- 에이전트에 호스트 디스크 Vault 경로를 직접 노출하면 원격/k3s 배포 및 멀티 백엔드(Hermes/OpenClaw) 호환이 깨지고, 캐릭터 격리·`recall_policy`·`invalid_at`·`core/SOUL.md` 보호 정책을 우회할 수 있다.

## 고려한 대안
1. **로컬 Vault 디렉토리 직접 마운트/심링크**: 에이전트 내장 `grep`/`glob` 도구를 재사용할 수 있으나 원격/k3s 환경에서 동작하지 않고 서버 정책(`recall_policy`, 캐릭터 격리)을 강제할 수 없다.
2. **8개 이상 세분화 도구 추가 (`list`, `glob`, `grep`, `read`, `backlinks`, `links` 등)**: 기능이 중복되어 LLM 도구 선택 오류가 증가하고 토큰 오버헤드가 커진다.
3. **REST/MCP 7-Tool 확장 + `memory_read` 경로/줄 범위/역링크 통합 (채택)**:
   - 기존 5개 도구에 `memory_list`, `memory_grep` 2개만 추가해 총 **7개**로 유지한다.
   - `backlinks`는 별도 도구로 늘리지 않고 `memory_read` 응답 메타데이터(상한 20건)에 통합하며, 초과분은 `memory_grep`으로 `[[...]]` 역추적할 수 있게 한다.
   - 업계 표준 패턴(Anthropic Memory Tool, OpenClaw `memory_search`/`memory_get`, Basic Memory `read_note` backlinks, Google AIP-158 opaque cursor, Go RE2 linear-time regex)을 따른다.

## 결정
1. **REST 엔드포인트 확장 (`internal/httpapi/browse.go`)**:
   - `GET /v1/notes`: 쿼리 파라미터 `category`, `glob`, `status`, `include_invalid`, `scope` (`private` 기본 | `group`), `sort` (`updated_desc` 기본 | `path_asc` | `occurred_desc`), `limit` (기본 50, 상한 100), `cursor` (AIP-158 opaque base64url). 응답 `{items, next_cursor, total}`에 본문(`body`)은 포함하지 않는다.
   - `POST /v1/grep`: JSON 요청 `{query, regex, case_sensitive, category, glob, include_invalid, scope, context_lines, max_matches}`. `POST`를 사용해 정규식 URL 이스케이프 오류와 액세스 로그 내 검색어 노출을 방지한다. 응답 `{matches, scanned_files, truncated}`는 `rel_path ASC, line ASC`로 결정론적 정렬한다.
   - `GET /v1/notes/by-path?path=<rel_path>&start_line=&end_line=&confirm=&character=`: Go 1.22+ `ServeMux`에서 리터럴 `/by-path`가 `{id}`보다 우선하므로 `%2F` 인코딩 문제를 피하고 경로 조회만 엄격히 수행한다(`id` 폴백 없음).
   - `GET /v1/notes/{id}`: 기존 계약 유지 + 선택적 `start_line`, `end_line`(1-based inclusive) 지원.
2. **MCP 및 Hermes/OpenClaw 플러그인 7-Tool 계약**:
   - 도구 7개: `memory_recall`, `memory_list`, `memory_grep`, `memory_read`, `memory_write`, `memory_update`, `memory_forget`.
   - `memory_read`는 `id` 또는 `path` 중 정확히 하나를 받는다(LLM 호환을 위해 스키마에 최상위 `oneOf`/`anyOf`를 쓰지 않고 핸들러에서 검증). `start_line`, `end_line`을 선택 인자로 받으며 응답에 `total_lines`, `start_line`, `end_line`, `truncated`, `backlinks`를 선택적으로 포함한다.
   - 도구 설명에 역할을 명확히 분리한다(`memory_recall`=의미/랭킹 검색, `memory_list`=경로/메타 브라우징, `memory_grep`=본문 정확한 텍스트·정규식 검색, `memory_read`=단건/줄 범위 읽기+역링크).
   - 얇은 백엔드 플러그인은 모든 신규 도구도 동일한 HTTP 계약과 타임아웃으로 호출한다.
3. **정책 및 가시성 경계 (`internal/policy/browse.go`)**:
   - `list`와 `grep`은 **owner-only**로 제한한다(`character` 파라미터 전달 시 조용히 무시하지 않고 `400` 반환). 교차 캐릭터 조회는 기존 `memory_recall`과 단건 `memory_read(character=...)`에만 유지한다.
   - `invalid_at != nil` 노트는 `list`, `grep`, `backlinks`에서 기본 제외한다(`list`/`grep`은 `include_invalid: true`로 opt-in 가능).
   - `recall_policy: ask_first`: `list`에서는 `private` 스코프에 한해 본문 없는 메타데이터 스텁을 노출하고, `grep`에서는 오라클 정보 유출을 막기 위해 **완전 스킵**한다.
   - `recall_policy: scoped_implicit` / `scoped_explicit`: `scope=group`에서는 `list`와 `grep` 모두에서 제외한다(`scope` 미지정 시 `private`, 미지원 값은 `400`).
   - `dreams/`: `list`, `grep`, `backlinks`에서 기본 제외한다. `category=dreams` 또는 `glob`의 첫 리터럴 세그먼트가 `dreams`일 때만 포함하며 `**/*.md` 같은 와일드카드로는 포함되지 않는다.
   - `backlinks`: SQLite `edges`(`idx_edges_dst`)에서 소유자 본인의 유효한 노트만 조회(최대 20건, 최신순)하되 `ask_first`/자기 자신/`dreams` 소스를 제외한다. 교차 캐릭터 읽기 및 미확인 `ask_first` 읽기에서는 `backlinks`를 반환하지 않는다.
4. **줄 번호 일관성·Glob·Grep 안전 상한**:
   - 공용 `SplitLines(body)`(`\r\n`→`\n`, 마지막 단일 `\n` 제거)를 `grep`과 `read`가 공유해 `grep`의 `line` N과 `memory_read(start_line=N, end_line=N)`이 1:1 일치하도록 보장한다. `grep`은 본문(`body`)만 검색한다.
   - `glob`은 외부 의존성 없이 Go stdlib `path.Match` + 반복/DP `**` 세그먼트 매처(`O(P*S)`)로 구현하며, 슬래시 없는 패턴(`*foo*`)은 파일명(`path.Base`)에 매칭한다. 패턴 길이 ≤256B, `**` ≤4개로 제한하고 사전 문법 검증 실패 시 `400`을 반환한다.
   - `grep`은 Go stdlib RE2(선형 시간, ReDoS 방지)를 사용하며 상한을 강제한다: 쿼리 1–256B, `max_matches` 기본 20 / 최대 100, 파일당 최대 20건, `context_lines` 0–3, 매치 줄 240B(매치 중심 UTF-8 rune-safe 절단), 컨텍스트 줄 120B(UTF-8 rune-safe), 최대 스캔 파일 2,000건, 누적 응답 텍스트 32 KiB.
   - `grep`과 `list`는 SQLite 인덱스를 우선 조회하고(`s.index == nil`일 때만 Vault FS 폴백), `read`는 항상 Vault 원본을 읽는다(워처 디바운스 구간만큼 인덱스 지연 가능).

## 결과
- 에이전트가 백엔드·배포 환경(Docker/k3s/Hermes/OpenClaw)에 무관하게 `list/glob → grep → read(path, start_line, end_line) → wikilinks/backlinks` 흐름으로 Vault를 탐색할 수 있다.
- 서버 단일 경계에서 캐릭터 격리, `recall_policy`, `scope`, `invalid_at`, `dreams/` 제외, `SOUL.md` 보호가 일관되게 유지된다.
- 외부 의존성을 추가하지 않고 기존 레이어 DAG와 파일 크기 상한(450 LOC)을 유지한다.
