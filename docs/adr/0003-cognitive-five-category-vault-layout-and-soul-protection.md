---
id: ADR-0003
title: 인지과학 5대 축 기반 단일 원천 Vault 구조 및 멀티 캐릭터 격리
status: accepted
date: 2026-12-17
---

# ADR-0003: 인지과학 5대 축 기반 단일 원천 Vault 구조 및 멀티 캐릭터 격리

## 맥락
- 인간 기억 분류학(Tulving, Squire, Conway Working Self, Prospective Memory)과 에이전트 메모리 아키텍처(CoALA, Letta MemFS, LangMem, OpenClaw, Basic Memory 등)를 비교한 결과, 절차 기억(대응 규칙·루틴)과 미래 기억(약속·기념일 트리거)이 빠지면 장기 컴패니언 품질이 저하되며, 경계가 겹치는 폴더가 많으면 LLM 쓰기 라우팅 모호성이 발생한다.
- 다수의 캐릭터를 단일 서버에서 동시 운영해야 하므로 관례가 아닌 코드 수준의 파일시스템·인증 격리가 필요하다.

## 고려한 대안
1. **단일 플랫 폴더 + 태그 분류**: 구현은 단순하나 쓰기 위치 기준이 불명확해 중복·충돌 노트가 누적된다.
2. **다단계 계층 폴더 + 다중 복사본**: 세부 분류는 가능하나 LLM 라우팅 오류와 동기화 불일치(split-brain)가 발생한다.
3. **5대 인지 카테고리 + 사실당 단일 파일(폴더 깊이 ≤ 2단계) + `os.OpenRoot` 격리 (채택)**: 분류 모호성과 경로 탈출 위험을 동시에 해소한다.

## 결정
1. **캐릭터 Vault 5대 인지 카테고리** 구조 채택(폴더 깊이 ≤ 2단계):
   - `core/SOUL.md`: 불변 Working Self — **API 쓰기 403 차단**
   - `core/PINNED.md`: 상시 주입 핵심 요약(토큰 예산 상한)
   - `episodic/YYYY/MM/YYYY-MM-DD_<slug>.md`: 일화/자서전 기억 (`occurred_at`, 선택적 `affect_pad`, `affect_resolved`, `resolution_note`)
   - `semantic/user.md`, `semantic/relationship.md`, `semantic/entities/<slug>.md`: 사실당 단일 파일 의미·관계·인물 기억 (`valid_at`, `invalid_at`, `supersedes`)
   - `procedural/<slug>.md`: 절차 기억 — 대응 규칙·루틴 + 결정론적 키워드 `triggers`
   - `prospective/<slug>.md`: 미래 기억 — 약속·기념일 (`due_at`, `triggers`, `status: open|completed|cancelled|snoozed`)
   - `dreams/YYYY-MM-DD.md`: 오프라인 성찰 감사 로그(기본 리콜 제외)
2. `category`는 디렉토리 경로에서 유도해 드래그앤드롭 이동 시 메타데이터 불일치를 방지한다.
3. **프론트매터 정책**: 단일 `invalid_at` + `supersedes`로 무효화 모델을 단순화하고, `recall_policy`(`normal | scoped_implicit | scoped_explicit | ask_first`)로 노출 게이팅을 강제한다.
4. **멀티 캐릭터 격리**: `X-API-Key`(또는 `Authorization: Bearer`)로 `Principal{Character, CrossReadPolicy}`를 식별하고, 모든 파일 I/O는 Go `os.OpenRoot`로 해당 캐릭터 Vault에 커널 수준 격리한다. 타 캐릭터 쓰기는 403 차단, 교차 읽기는 설정에 명시된 경우에만 허용하며 응답에 `source_character`를 표기하고 `scoped_*`/`ask_first` 노트는 제외한다.

## 결과
- 실시간 쓰기 시 에이전트가 저장 위치를 명확히 결정할 수 있다.
- `SOUL.md` 변조와 심링크/경로 탈출(`../../other/core/SOUL.md`)이 코드 수준에서 차단된다.
