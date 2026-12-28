---
name: go
description: Go implementation and module conventions
apply: by file patterns
globs: ["**/*.go", "go.mod", "go.sum"]
---

# Go

- Keep command entry points small. Use internal packages for implementation
  details. Introduce a public package only for an agreed consumer contract.
- Prefer the standard library and cohesive components. Use constructors for
  components with dependencies. Define small interfaces at the consumer when
  there is a concrete need. Avoid pass-through layers.
- Document exported types, fields, functions and interface methods. State units
  and zero-value semantics when they affect interpretation.
- Pass context.Context first for cancellable operations. Close owned resources
  and make goroutine lifetimes explicit.
- Wrap errors with operation context and %w when callers need the cause.
  Preserve cancellation and deadline errors. Use errors.Is or errors.As for
  classification. Avoid logging the same failure at multiple layers.
- Use contextual log/slog calls and structured fields for service diagnostics.
  Keep CLI output and diagnostics on separate streams.
- Run gofmt and goimports. Keep module metadata tidy and commit generated
  changes only when their inputs change.
