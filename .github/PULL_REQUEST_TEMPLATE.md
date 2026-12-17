<!-- Title in English, conventional-commit format (becomes the squash-merge subject), with `!` for a breaking change. e.g. "feat: add hub-dampened wikilink expansion to recall" -->

## Summary
<!-- What and why. Lead with the smallest picture that shows the change: a call tree, a file tree, or a diff sketch. For every new constant, threshold, or special-cased status, add a line: why this value / branch and not the alternative. For a breaking change, name what was removed and what replaces it. -->

## Related issues
<!-- `Closes #N` or `Part of #N`, on its own line -->

## Related decisions
<!-- The ADRs or decision issues this change implements or relies on: ADR-0001 / #N -->

## Runtime evidence
<!-- Unit tests are not runtime verification. For any behavioral change, paste
     real HTTP/MCP responses, server logs, or eval p95 benchmark output
     proving the behavior, before and after. Write "N/A: no runtime behavior
     change" only when the diff is non-runtime (docs, config, tooling). -->

## Merge danger
<!-- Door: one-way (hard to undo: vault frontmatter schema, REST/MCP contract, config keys, or hard-delete behavior) or two-way (a revert undoes it).
     Blast radius: what a defect breaks, in one line. -->

## Checklist
- [ ] New or changed behavior ships a test in this PR, committed failing first as its own `test:` commit (or the `skip-tests` label justified)
- [ ] Runtime evidence attached above, or N/A justified
- [ ] No unverified assumptions: upstream docs and the running behavior checked first
- [ ] A breaking change carries `!` in the title and the `breaking` label
- [ ] Vault isolation (`os.OpenRoot`), `core/SOUL.md` 403 protection, and log privacy (no note bodies/diffs/keys logged) preserved
- [ ] Obsidian YAML frontmatter custom properties preserved via `yaml.Node` round-trip
