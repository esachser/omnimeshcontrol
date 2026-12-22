# E16. Observability and daily operation

| Priority | Milestone | Size | Repos | Depends on |
| --- | --- | --- | --- | --- |
| P1 | 0.4 | M | all | E06 |

## Where it stands

This is one of the strongest areas: OpenTelemetry metrics and traces in both components, a Prometheus endpoint, trace headers added to HTTP, and metrics for authorization decisions.

## What is missing or could be better

- The data plane writes plain text with the standard `log` package (about 170 calls in 30 files), including lines per connection, with no levels or fields. The control plane already uses structured logs. *[read]*
- No ready dashboards, alerts or runbooks.
- No command answers "why can't A talk to B?", which is the question operators will ask most.
- The driver reports nothing to the agent.
- RFC-REVIEW.md raises two valid points to settle: too many metric series in large meshes, and the limits of tracing for plain TCP.

## Proposal

Add these commands to `omnimeshctl`:

| Command | Answers |
| --- | --- |
| `status` | Are all nodes connected, with the latest configuration? |
| `doctor` | Is this node ready: driver, SPIRE, DNS, clock, ports, certificates? |
| `explain A B --port --path` | Which policy allows or denies, and which route is used? |
| `tap` | Live connections, with permission and audit |
| `support-bundle` | Logs, configuration and versions, with secrets removed |

The authorization logic exists twice, in the control plane evaluator and in the data plane engine, and they do not behave the same: the control plane version ignores labels, ports, HTTP rules, validity dates and open namespaces. `explain` must use the **data plane's** engine, shared as a library, or its answers will be wrong.

## Tasks

- [ ] E16-1 Structured logs in the data plane, and a sampled access log. Replace the standard `log` package in `omnimeshdp` with `log/slog` and write JSON, as the control plane does: a level for each message, fields instead of formatted text (node, service, identity, error), and the logger passed to constructors, not a global one. Requested by Eduardo on 2026-12-22
- [ ] E16-2 Windows Event Log and journald output
- [ ] E16-3 Health and readiness endpoints in the agent
- [ ] E16-4 `status` and `doctor`, including whether each agent applied its configuration (known since E06-4)
- [ ] E16-5 One shared authorization engine, and `explain`
- [ ] E16-6 `support-bundle`
- [ ] E16-7 Grafana dashboards and alert rules, tested in the lab
- [ ] E16-8 Limits for metric series, and guidance
- [ ] E16-9 Driver counters as metrics
- [ ] E16-10 One configuration loader for the control plane: `cmd/omnimeshcontrol/main.go` still reads about 27 environment variables directly. Move them to `internal/adapter/config` (YAML file from `--config` or `OMNIMESH_CONFIG`, environment overrides, validated once at startup), keeping every existing variable working. The node identity template already uses it (E06-1)

## Done when

- Someone who did not write the code finds the cause of five prepared faults using only the tools and runbooks.
- Every alert links to a runbook.
