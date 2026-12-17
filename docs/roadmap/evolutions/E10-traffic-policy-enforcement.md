# E10. Traffic policy enforcement

| Priority | Milestone | Size | Repos | Depends on |
| --- | --- | --- | --- | --- |
| P1 | 0.4 | L | omnimeshdp, omnimeshcontrol | E04, E06 |

## Where it stands

Working in the data plane: retries with backoff; random, round robin and least connections balancing; weighted split between versions or networks.

## What is documented but does not happen

| Feature | Documented | Reality |
| --- | --- | --- |
| Circuit breaker | yes | Configured and distributed. The data plane has no code that uses it *[read, confirmed by search]* |
| Rate limit | yes | Same |
| Outlier detection | yes | Same |
| Weighted round robin | yes | Plain round robin; endpoint weights are ignored *[read]* |

This is more than a missing feature: an operator who applies a rate limit today gets a success message and no protection.

## What is incorrect

**The names of retry conditions do not match.** The control plane documents and tests `connection-failure`, and for TCP services it is the only value accepted. The data plane only knows `connect-failure`, `connect_failure`, `reset`, `5xx` and `all`. So a policy with the documented name alone **turns connection retries off**, and a TCP service has no valid way to write the condition. *[read]* `policy_validator.go:57`, `proxy/router.go:956`

**Fixed by E10-1:** the protocol has an enum for the conditions, both sides accept the old names, and the control plane rejects unknown ones.

Also: the maximum ejection percentage is 0 to 1 in validation and documented as 0 to 100 in the protocol.

## Proposal

1. First: fix the names, accept the old ones as aliases, and make the control plane **reject or warn about** policies that agents cannot enforce.
2. Have each agent report its capabilities when it registers.
3. Implement in this order: timeouts, circuit breaker, concurrency limit, rate limit, outlier detection.
4. Keep rate limits local to each node in 1.0, and say so in the documentation. A global limit comes after 1.0.

Retries need a safety rule: by default, retry HTTP only for idempotent methods, with a retry budget to avoid storms.

## Tasks

- [x] E10-1 Align the retry names through enums in the protocol, with a contract test
- [ ] E10-2 Capability reporting, and rejection of unsupported policies
- [ ] E10-3 Connect, request and idle timeouts
- [ ] E10-4 Circuit breaker, with its state visible in metrics
- [ ] E10-5 Concurrency and rate limits
- [ ] E10-6 Outlier ejection, local first, then shared through the control plane
- [ ] E10-7 Endpoint weights
- [ ] E10-8 Retry budget and idempotency rule
- [ ] E10-9 Session affinity (evaluate)
- [ ] E10-10 Correct the README until each feature ships

## Done when

- Every field accepted by the API changes behaviour in a test, or is rejected.
- A failing endpoint stops receiving traffic within the configured window, shown in the end-to-end lab.
