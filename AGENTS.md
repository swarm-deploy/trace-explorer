# Trace Explorer

Trace Explorer is a standalone Go project for reading distributed traces and
producing compact views for downstream tools. Check the README for the current
implementation status.

## Working agreement

- Read this file and inspect the YAML frontmatter in `.ai/rules/*.md` before
  editing. Read each rule with `apply: always` and every rule with
  `apply: by file patterns` whose `globs` match the affected repository paths.
  Recheck when the scope grows. Mention the applicable rules in the first update.
- For research, design or review requests, report findings and wait for an
  implementation request. For an approved task, implement the agreed scope.
  Resolve material open decisions about public APIs, trace semantics, new
  infrastructure or operational costs with the maintainer first. Explain the
  trade-offs and recommend an option. Handle routine local choices independently.
- Keep changes focused. Preserve unrelated work. Update documentation and
  examples together with observable changes.
- For Go and build changes, run `make check`. Validate workflow changes with
  `actionlint` when available. Report what passed, what failed and any skipped
  checks with reasons.

## Commits and pull requests

- Use Conventional Commits for commit messages and PR titles, with a concise
  English imperative description, for example `fix: preserve orphan spans`.
- Review the diff before submitting. Include `## User-facing changes` and
  `## Events` in PR descriptions. Describe observable effects and any event
  contract changes. Write `None` for sections with no impact. Include verification
  results.
- Open, merge or release changes only within the scope of the request.
