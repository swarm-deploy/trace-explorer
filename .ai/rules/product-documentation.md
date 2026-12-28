---
name: product-documentation
description: Guides for Trace Explorer users, operators and API consumers
apply: by file patterns
globs: ["README.md", "docs/**", "!docs/architecture/**", "docker-compose.yml", "examples/**", "*.example.yaml"]
---

# Product documentation

Help the reader make a decision, perform a task or diagnose an outcome.
Keep the README focused on what Trace Explorer does, first deployment and
links to the relevant guides.

Choose the structure that fits the question. Use only what the reader needs.

- For a procedure, state prerequisites, show the action and explain how to
  verify the result. Call out destructive effects before the step.
- For a setting, give its exact key, accepted values, default or omission
  behavior and any restart or compatibility implications that affect use.
- For troubleshooting, start with an observable symptom, then show how to
  distinguish causes and recover safely.

Explain implementation details only when they change what the reader must do
or expect. Keep Go types, SQL column names, migration IDs and internal call
sequences out of ordinary usage instructions.

For example, tell readers to use `provider: tempo` with the `/select/tempo`
prefix for VictoriaTraces. They can connect without knowing how the two
backends share a query adapter.
