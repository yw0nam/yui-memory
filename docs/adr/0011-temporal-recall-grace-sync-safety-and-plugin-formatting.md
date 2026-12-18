---
id: ADR-0011
title: 시간 경과(Time Elapse) 리콜 정책, 동기화 충돌 보호 및 플러그인 시간 포맷터
status: accepted
date: 2026-12-18
amends: ADR-0006
---

# ADR-0011: 시간 경과(Time Elapse) 리콜 정책, 동기화 충돌 보호 및 플러그인 시간 포맷터

## 맥락
- 서버 `RecallItem`은 이미 `occurred_at`, `due_at`, `status` 필드를 UTC RFC 3339 형식으로 반환하지만, Hermes와 OpenClaw 플러그인 포맷터가 이를 버리고 `## title\nbody`만 렌더링해 에이전트가 기억의 경과 시간과 마감 임박·연체 여부를 인지하지 못했다.
- Hermes 플러그인의 `queue_prefetch`가 포맷 완료된 문자열을 캐시하고 있어, 백그라운드 프리패치 후 시간이 지난 뒤 소비될 때 상대 시간 표현이 어긋날 수 있었다.
- `internal/index/recall.go`의 결정론적 `prospective` 리콜은 상한(`now + remindWindow`)만 검사하고 하한이 없어, 오래 연체된 `open` 노트가 매 턴 1200 토큰 예산을 잠식해 하이브리드 검색 결과를 밀어내는 문제가 있었다. 또한 `config.go`와 `cmd/yui-memory/main.go`에 `remind_window` 배선이 누락되어 있었고, Helm Chart `configmap.yaml`이 `KnownFields(true)` 중첩 YAML 스키마와 불일치했다.
- 원격 서버의 Vault를 Syncthing 등으로 양방향 동기화하거나 Obsidian에서 노트를 편집·복제할 때 다음 두 가지 실사용 결함이 확인되었다.
  1. `.sync-conflict-*.md` 파일이나 동일 `id` 복제본이 인덱스에 upsert되면 `note_id` 중복 매칭으로 원본 행을 덮어쓰고, 충돌본 삭제 시 원본 노트가 재인덱싱 전까지 소실된다.
  2. Obsidian의 로컬 Date & time 속성 형식(`YYYY-MM-DDTHH:MM`, 초·오프셋 없음)이 `yaml.v3` 파싱 실패(`ErrInvalidFrontmatter`)로 조용히 누락된다.

## 고려한 대안
1. **에빙하우스 망각 곡선 / ACT-R 강화 / 연속 PAD 감정 감쇠 도입**: 장기 동반자 기억에서 희귀하지만 중요한 사건을 인위적으로 삭제하거나, 허브 감쇠 정책과 충돌하는 빈익빈 부익부 루프를 유발하며 실증 이득이 부족해 제외한다.
2. **서버 측에서 상대 시간 문자열 렌더링**: 서버 응답이 실행 시각과 사용자 타임존에 결합되어 평가(eval) 결정론과 다중 타임존 클라이언트 호환성이 깨진다.
3. **서버는 UTC + 결정론적 하한 정책 유지, 플러그인에서 절대+상대 시간 렌더링 + 동기화 충돌 방어 (채택)**:
   - 서버는 UTC RFC 3339와 결정론적 `prospective` 연체 하한(`prospective_overdue_grace`, 기본 `168h`/7일)만 책임진다.
   - Hermes/OpenClaw 플러그인은 공유 Golden Fixture(`integrations/testdata/recall_format_golden.json`)를 기준으로 절대 날짜 + 상대 경과(`min`/`h`/`d`) 및 연체 강조(`**overdue ...**`)를 일관되게 렌더링한다.
   - Vault/Watcher/Service 경계에서 동기화 아티팩트와 중복 ID 덮어쓰기를 차단하고, Obsidian 로컬 날짜·시간 형식을 설정된 기본 IANA 타임존으로 파싱한다.

## 결정
1. **연체 `prospective` 자동 리콜 하한 및 정렬 (`internal/index/recall.go`, `internal/config/config.go`, `cmd/yui-memory/main.go`)**:
   - `recall.prospective_overdue_grace`(환경변수 `YUI_MEMORY_PROSPECTIVE_OVERDUE_GRACE`, 기본 `168h`, `"7d"` 축약 및 `"0s"` 명시 허용, 음수 거부)와 `recall.remind_window`(기본 `24h`), `recall.default_timezone`(기본 `UTC`, IANA 타임존 검증, `time/tzdata` 내장)을 추가하고 `main.go`에 배선한다.
   - 결정론적 `due` 리콜은 폐구간 `[now - grace, now + remindWindow]`만 포함하며, `due_at` 최신순으로 정렬해 오래된 연체가 하이브리드 결과를 밀어내지 않게 한다.
   - 트리거 매칭, 하이브리드 검색, `GET /v1/notes` 무손실 탐색은 grace로 차단하지 않는다. `dream`은 자동 만료(`status: cancelled`)를 쓰지 않는다.
   - Helm Chart `charts/yui-memory/templates/configmap.yaml`, `values.yaml`, `values.schema.json`을 중첩 YAML 스키마(`embed`, `rerank`, `recall`)로 정합화한다.
2. **동기화 충돌·중복 ID 보호 및 Obsidian 로컬 날짜 파싱 (`internal/model/ignore.go`, `internal/vault/timeparse.go`, `internal/service/sync.go`, `internal/dream/dream.go`)**:
   - Layer 0 공통 무시 규칙(`IsIgnoredSegment`/`IsIgnoredRelPath`)으로 `.git`, `.obsidian`, `.stfolder`, `.stversions`, `.stignore`, `.DS_Store`, `.yui-state.json`, `.yui-tmp-*`, `.syncthing.*`, `~syncthing~*`, 대소문자 무시 `.sync-conflict-`를 `watcher`, `vault`, `service`에 일괄 적용하고 충돌 파일 감지 시 경고 로그를 남긴다.
   - `SyncPath`와 `RebuildCharacter`에서 동일 `note_id`의 기존 `rel_path`가 디스크에 살아 있으면 복제 파일이 원본을 덮어쓰지 않도록 보호한다.
   - 오프셋 없는 로컬 날짜·시간(`YYYY-MM-DDTHH:MM[:SS]`, 공백 구분 포함)은 설정된 `default_timezone`으로 파싱해 UTC로 정규화한다. 진짜 깨진 frontmatter 파일 수는 `DreamReport.invalid_frontmatter_count`로 보고한다.
3. **플러그인 시간 포맷터 및 Hermes 구조화 프리패치 캐시 (`integrations/hermes/`, `integrations/openclaw/`, `integrations/testdata/recall_format_golden.json`)**:
   - 타임스탬프가 없는 기존 노트는 기존 포맷(`## Title\nBody`)을 그대로 유지해 하위 호환성을 보장한다.
   - `occurred_at`은 `[YYYY-MM-DD (Nd ago)]`(클럭 스큐로 미래인 경우 음수 미표기), `open` 상태 `due_at`은 `[due YYYY-MM-DD (in Nh)]` / `[**overdue Nd** (due YYYY-MM-DD)]`, `completed`/`cancelled`는 `[completed, YYYY-MM-DD]`로 렌더링한다.
   - Hermes `YuiMemoryProvider`는 포맷된 문자열 대신 구조화 응답(`_queued_data`)을 캐시하고 `prefetch()` 소비 시점의 `clock`과 `timezone`으로 렌더링한다.
   - `eval/yui_eval/runner.py`에 선택적 `now` 패스스루를 추가해 `first_activity` 재회 프로브(`eval/fixtures/reunion_probes.yaml`)를 결정론적으로 검증할 수 있게 한다.

## 결과
- **장점**: 에이전트가 기억 시점·마감·연체를 명확히 인지하면서도 서버는 UTC 결정론과 백엔드 중립성을 유지한다. Syncthing 양방향 동기화·Obsidian 편집 시 발생할 수 있는 원본 소실과 날짜 파싱 실패를 사전에 차단했다.
- **트레이드오프**: Python과 TypeScript 양쪽에 포맷터가 존재하므로 `integrations/testdata/recall_format_golden.json` 공유 골든 픽스처로 드리프트를 지속적으로 통제해야 한다.
