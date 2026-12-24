# yui-memory: Agent Guide

`yui-memory` is a backend-agnostic, Obsidian-compatible companion long-term memory server written in Go for YUI backend agents (Hermes Agent and OpenClaw). Each character owns an isolated Markdown Vault organized into five cognitive categories (`core`, `episodic`, `semantic`, `procedural`, `prospective`) plus `dreams/`, indexed by a disposable SQLite sidecar (`FTS5` trigram + `modernc.org/sqlite/vec` + hub-dampened wikilink graph + deterministic triggers). [`GLOSSARY.md`](GLOSSARY.md) defines the domain vocabulary.

## Privacy and zero-PII repository policy

Because `yui-memory` manages long-term personal and companion memories, **zero personal data or private operational metadata may ever enter this repository** (code, tests, eval fixtures, ADRs, docs, commit messages, PR descriptions, or git history):

- Never commit real user memories, real conversation logs, real personal/character names, real dates tied to private events, local OS usernames or home paths (e.g. `/home/<user>`), internal hostnames or LAN IPs, real API keys/tokens, external personal tracker IDs, or "owner decision" labels.
- Use **strictly synthetic placeholders** in all tests, eval fixtures, config examples, and documentation (`alice`, `bob`, `charlie`, `dana`, `127.0.0.1`, `<api-key>`).
- Keep `docs/adr/NNNN-slug.md` strictly technical: state only the problem, the options considered, the chosen resolution, and its consequences.

## Layout

| Path | Holds | Follows |
|---|---|---|
| `cmd/yui-memory/` | CLI entrypoint and process wiring only | Composing-file rule below |
| `internal/model/` | Layer 0 domain types, frontmatter, errors, flat API views | Stdlib only (`depguard`, `internal/arch_test.go`) |
| `internal/config/`, `policy/`, `sanitize/` | Layer 1 pure configuration, recall policy, input sanitization | Layer 0 only; no sibling imports |
| `internal/vault/`, `index/`, `watcher/`, `embed/`, `rerank/` | Layer 2 filesystem vault, SQLite index/recall, fsnotify watcher, HTTP clients | Layer 0–1 only; no sibling imports |
| `internal/service/`, `dream/` | Layer 3 application use cases and dream reflection runner | Layer 0–2 only; no sibling imports |
| `internal/httpapi/`, `mcpapi/` | Layer 4 REST `/v1/*` and Streamable HTTP `/mcp` transports | Layer 0–3 only; no sibling imports |
| `integrations/hermes/`, `integrations/openclaw/` | Thin backend plugins (Python / TypeScript) | Fail-open hooks; zero vault/SQLite coupling |
| `eval/` | Offline probe & LongMemEval recall/latency harness | Public HTTP/MCP contract only |
| `charts/yui-memory/` | Kubernetes / k3s Helm chart | `helm lint --strict`, Secret-only API keys, PVC keep policy |
| `hack/`, `scripts/ci/` | Layout, file-size ratchet, and test-guard scripts | `check-file-size.sh` self-tested; `test-guard.sh` syntax-checked in `make verify` |
| `docs/guide/` | User guides, one topic per page; the README links to them | `CONTRIBUTING.md` docs rules |
| `docs/adr/`, `docs/agent-guide/`, `docs/agents/` | Permanent ADRs and agent workflow guides | Read before designing changes |
| `test/e2e/` | End-to-end tests (`-tags e2e`) | Real server, temp vault/index, zero mocks |

## Modularity and separation of concerns

- Split production files by cohesive concern *inside* an existing package (target **150–350 LOC**; CI hard cap **450 LOC** enforced by `hack/check-file-size.sh` with a ratchet allowlist in `hack/file-size-allowlist.txt`).
- Do **not** create a new Go package for a single type or a shallow pass-through wrapper. Follow Go's package-by-cohesion guidance and Ousterhout's Deep Modules principle: keep a small public API with focused sibling files (`store.go`, `paths.go`, `io.go`, `search.go`, `graph.go`) inside the package.
- Keep production functions concise and flat: `.golangci.yml` enforces `funlen` (≤80 lines / ≤55 statements, comments ignored) and `gocognit` (≤25). Test files (`*_test.go`) are exempt from both file-size and function-length/complexity caps so table-driven behavioral tests stay readable.
- Keep orthogonal responsibilities in separate files: DDL/schema stays separate from tokenization/vector math/ranking; transport registration stays separate from per-tool handler logic; `cmd/yui-memory/main.go` stays pure wiring with zero business loops.

## Development work

Any code change beyond a trivial single-file edit follows [`CONTRIBUTING.md`](CONTRIBUTING.md). It carries the mandatory work rules (worktree to PR, failing test first, English tracker, runtime evidence), the code rules, and the review checklist.

## Tracker and commit conventions

- Open every issue from the matching template in `.github/ISSUE_TEMPLATE/` (bug, feature_task, spike, decision) and fill `.github/PULL_REQUEST_TEMPLATE.md` for review requests.
- No AI attribution. Commit messages and PR bodies carry no "AI worked on this" trailer: no `Co-Authored-By: Claude…`, no `Generated with …`, no `🤖`, no equivalent in any language. Write the message as the change itself. This overrides any default trailer the harness suggests.
- Decisions live permanently in `docs/adr/NNNN-slug.md` and record only the technical problem, the options considered, the chosen resolution, and its consequences (no personal data, character names, external tracker IDs, or owner-decision labels). Read active ADRs before designing a change. Ephemeral batch specs stay outside the repo.
- Evidence-gated claims. A bug-prevention claim needs a measured RED (a failing test, a repro, or a per-bug gating table). A numeric claim (line counts, edit sites) cites its measurement. Unverified claims are rejected on sight. `docs/agents/issue-tracker.md` § Claim discipline holds the rules.

## Engineering principles

- Before designing a solution, look for an existing implementation, a published standard (an RFC, a specification, an upstream reference design) and how established products solve the same problem. Follow it, and name it in the spec or ADR.
- A PR that drops or replaces a contract follows [`CONTRIBUTING.md` § Breaking changes](CONTRIBUTING.md#breaking-changes) and marks the change as breaking.
- Choose the simplest implementation that fully meets current requirements. Write the least code that does the job while keeping it readable and keeping the project structure. Add an abstraction, config value or layer of indirection only when a current requirement needs it.
- Grow the system in layers. Start from a minimal end-to-end working version and add features on top of working results. Every step keeps the system working end to end.
- Composing files (`cmd/yui-memory/main.go`) only import modules and route inputs and outputs between them. Logic lives in its own module behind an explicit interface: inputs in, results out. A new handler, flag or branch goes into a module. A composing file that has started holding logic shows it as closures over shared state or a teardown that knows every part's cleanup; move that block into a module before adding to the file.
- Group files by feature inside a layered top level. `internal/` is strictly ordered left-to-right: `model` → (`config`, `policy`, `sanitize`) → (`vault`, `index`, `watcher`, `embed`, `rerank`) → (`service`, `dream`) → (`httpapi`, `mcpapi`) → `cmd/yui-memory`. A package imports only from layers to its left; sibling packages inside Layer 2 (`vault` and `index`) do not import each other. Inside a layer, a folder holds one feature's files. Tests, types and validators sit beside their code. `.golangci.yml` `depguard` and `internal/arch_test.go` enforce the DAG.
- Write the test cases needed to confirm a feature works and stop there. Cases added for volume are an anti-pattern. [`docs/agent-guide/testing.md`](docs/agent-guide/testing.md) holds the rules.
- Prefer proven, maintained libraries when they lower overall complexity or raise stability. Check the dependencies already installed before implementing something yourself or adding a package, and read a library's docs and types before claiming it cannot do something.
- Make architecture decisions with a long-term view. Choose the design that lasts over a stopgap that must be replaced later.

## Finding code

State a location, a caller or a behaviour only from a lookup made in this session.

- For callers and usages of a symbol, use the language server's reference lookup when the agent has one. A text search matches letters and misses an aliased import or a re-export.
- For whether something exists, use an exact text search. A language server that has just started answers "no references" while it is still indexing; ask again before reporting none.
- For where a concept lives with no name to search for, a semantic or indexed search gives candidates. It returns results for things that do not exist; open the file before stating what it does.

## On-demand: read before the task

- Workflow, code rules, breaking changes, review checklist → `CONTRIBUTING.md`
- Writing or changing a test → `docs/agent-guide/testing.md`
- Issue and PR operations, decision issues, claim discipline → `docs/agents/issue-tracker.md`
- Domain terminology and vault categories → `GLOSSARY.md`
- Architectural decisions and rationale → `docs/adr/`
