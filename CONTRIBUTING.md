# Contributing to yui-memory

This is the single contributor guide. [`AGENTS.md`](AGENTS.md) carries the project orientation, the engineering principles and the on-demand docs index.

## Workflow

- All work lands through a PR from a worktree. `main` takes no direct commits. From the main checkout:

  ```bash
  git worktree add worktree/<name> -b <branch> main
  ```

- New or changed behaviour ships its test in the same PR. Commit the failing test first as its own `test:` commit, then the implementation (`feat:` or `fix:`), then any `refactor:`. [`docs/agent-guide/testing.md`](docs/agent-guide/testing.md) holds the test rules.
  The `test-guard` CI job fails a PR that adds more than 20 source lines and changes no test file. The `skip-tests` label bypasses it for a test-free change (rename, config-only, generated code).
- Write issues, issue comments, PR titles and PR bodies in English. Chat and `docs/adr/` bodies may be in Korean.
- Verify observable behaviour yourself (real HTTP/MCP responses, server logs, `go test -race` output, eval p95 report) and paste the output in the PR's Runtime evidence section. Ask the user only for what requires them.

## Code rules

- Comments are one line, in the present tense, and state only what the code cannot say itself. A numeric constant's comment may name the measurement it came from. Decision history, spec citations and issue numbers belong in the ADR, issue, and PR body.
- Docs state the current system declaratively and match the code. Change narrative, PR or issue numbers as prose, dated changelogs and future or unbuilt work belong in the tracker.

## Breaking changes

The contracts are the HTTP REST routes under `/v1/*`, the Streamable HTTP MCP tool schemas under `/mcp`, the Vault Markdown/YAML frontmatter schema, environment/config keys, and the Hermes/OpenClaw plugin config schemas. `main` moves; releases are the stable surface.

A PR that drops or replaces a contract deletes the old path outright: no compat layer, fallback, warning or migration. The PR:

- marks its title with `!` (`feat!:`, `fix!:`) and carries the `breaking` label;
- names in its body what was removed and what replaces it;
- updates every doc that describes the path, in the same PR.

Internal modules, names and file layout change freely.

## Review checklist

A review checks every diff against the rules in `AGENTS.md`, the rules above, and these traps:

- Value completeness. A diff that adds a field, a status, an event name or an enum value reaches every consumer of that value. A value one switch, allowlist or fallback leaves unhandled is a blocker.
- Outside input is untrusted. Input from users, the network or another process reaches the core only after a shape and vocabulary check. An unknown value takes a defined fallback.
- Races. Async, poll and teardown code is checked at the entry and the exit of every state: a poll that fires after shutdown, a waiter that never settles, a worker that writes after release.
- One source for the contract. Every consumer reads the one definition of a contract.
- No hardcoding. Endpoints, credentials, models and paths come from environment variables, YAML config, or Helm chart values.
- Vault isolation and `SOUL.md` immutability. Every character file operation runs through `os.OpenRoot` scoped to that character vault; API writes to `core/SOUL.md` and cross-character writes must return 403.
- Zero PII in repo. Diffs, tests, fixtures, ADRs, and docs contain zero personal data, real user/character names, local home paths/usernames, internal hostnames/IPs, secrets, or owner-decision labels; only synthetic placeholders (`alice`, `bob`, `charlie`).
- Privacy and log hygiene. Never log note bodies, diffs, or API keys at any log level; keep `.git/` out of the watcher and keep `index.db` 100% disposable.
- Keep production files and functions modular: split by cohesive concern within the package (CI caps production files at 450 lines via `hack/check-file-size.sh` with a self-tightening allowlist in `hack/file-size-allowlist.txt`, and `.golangci.yml` enforces `funlen` ≤80 lines / 55 statements and `gocognit` ≤25 on non-test Go code except the temporary grandfathered paths listed in `.golangci.yml`). Do not introduce shallow pass-through packages just to dodge a line cap.
- Obsidian frontmatter round-trip safety. Preserve unknown YAML keys (`aliases`, `cssclasses`, custom properties) via `yaml.Node` on updates.

## Finding your way

To learn why code is the way it is, start with `git blame <file>`. When blame lands on a move or refactor commit, find where the token first appeared:

```bash
git log -S'<token>' --reverse
```

## Reporting issues

Open an issue with the matching template in `.github/ISSUE_TEMPLATE/`: bug, feature / task, spike or decision.

## Commits and PRs

- The `pr-title` CI job checks the conventional type and an ASCII subject, and fails a PR body with a line starting with `Co-Authored-By:` or `Generated with`.
- Use conventional commits: `feat:`, `fix:`, `docs:`, `style:`, `refactor:`, `perf:`, `test:`, `build:`, `ci:`, `chore:`, `revert:`. The PR title is the squash-merge subject and uses the same format.
- Fill the [review template](.github/PULL_REQUEST_TEMPLATE.md): Summary (with a why-this-value line for every new constant, threshold or special-cased status), related issues, related decisions, Runtime evidence, Merge danger and the checklist.

## Before you open a PR

Run the checks CI runs:

```bash
make verify   # layout, test-guard syntax, file-size ratchet + self-tests
make lint
make test-race
make vuln
```
