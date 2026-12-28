---
name: testing
description: Choosing, writing and reviewing regression tests
apply: always
---

# Testing

- Identify the failure and its user impact. Exercise the cheapest entry point
  that owns the behavior. Extend an existing case when possible. For fixes,
  demonstrate the regression before and after the change when reproducible.
- Assert observable outputs, specific errors or external effects against
  independent expectations. Avoid coupling tests to private state, internal
  call order, source text or incidental wording.
- Prefer table-driven cases for related inputs. Keep unit tests deterministic
  and offline. Use explicit integration tests for live backends.
- For trace changes, select relevant cases such as out-of-order spans, missing
  parents, duplicate IDs, partial responses, cancellations and errors in a
  collapsed subtree. Check the evidence retained and any reported omissions.
- Verify limits at the I/O boundary. Use benchmarks for time and allocations.
  For compression comparisons, record the fixture, size metric and retained
  diagnostic evidence. Identify the tokenizer for token counts.
