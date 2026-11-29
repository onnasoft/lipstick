# Tunnel authentication audit

Scope: how a tunnel client proves it may serve a domain, and how the server checks that proof on
its public tunnel port (5051). It covers the setup request, the reverse connections, the mux
sessions, the relay between servers, and the client's verification of the server.

The method was reading the code paths, running probes against the live server (read-only, no
domain changed), and the tests that exist for each path.

## Checked and correct

| Check | Where | Evidence |
|---|---|---|
| Plain HTTP on 5051 gets no answer; TLS is required | the listener | live: `http://…:5051/health` returns nothing |
| The client always verifies the server certificate; no option skips it; TLS 1.2 minimum | `client/tlsconf` | `TestConfigAlwaysRequiresTLS12AndVerification` |
| The setup key is compared in constant time; an empty configured key never matches | `manager/routes.go` | `TestUpgradeRejectsEmptyConfiguredKey` |
| Reverse connections carry HMAC-SHA256(key, label‖ticket), not the key; labels separate each use of the key | `helper/tunnelauth.go` | `helper` tests |
| Tickets are 16 random bytes and single-use; a second use is refused | `manager/ticket.go`, `hub.go` | code: the pending ticket is deleted on use |
| Mux and relay nonces carry their time; a nonce outside the 2-minute window is refused before any lookup | `helper/tunnelauth.go`, `mux.go`, `cluster.go` | code |
| Mux and relay check the proof before looking at the disabled flag, and close silently on any failure | `mux.go`, `cluster.go` | code |
| The relay and mux paths answer nothing to an unproven caller | `mux.go`, `cluster.go` | code |

## Findings

| # | Severity | Finding | State |
|---|---|---|---|
| 1 | Medium | The setup path (`GET /`, port 5051) told a caller without the key which domains exist: an unknown domain got 404 "Domain not found", an existing one 401. It also revealed that a domain is disabled (403) without the key. Confirmed live with `localhost` (401) and `nobody-here.example.com` (404). | Fixed. The checks run in this order: domain lookup, key, disabled state. Every keyless caller now gets 401 "Unauthorized", the same as an unknown domain. Only a caller with the right key sees 403. Tests: `TestSetupAnswersAllKeylessCallersAlike`, `TestDisabledDomainIsRevealedOnlyWithTheKey`, `TestUpgradeRejectsUnknownDomain` (changed to 401). The mutant that restores the old 404 fails. Live probe after restart: both names answer 401. |
| 2 | Low | The mux and relay nonce cache (`nonceCache`, `maxNonceEntries` 100000) is not truly bounded. When full it only deletes nonces past the window; if all are still inside the window it keeps growing, and each call scans the map. | Open. Reaching it needs a valid proof first, so only a holder of a domain key can fill it. Proposed: refuse new nonces when full, as the visitor cache does. |
| 3 | Low | No rate limit on failed setup or proof attempts. Keys are at least 32 characters and random, so guessing is not feasible; the limit would be defence in depth. | Open. |
| 4 | Low | The domain name from the `Host` header is written to the log before any check, with no length limit. The HTTP parser rejects control characters in the header, so a line cannot be forged; a long name can still make the log noisy. | Open. |
| 5 | Design | The setup request sends the domain key in the `Authorization` header on every control connection. It travels inside TLS, to a server whose certificate the client verifies. A challenge-response setup would keep the key off the wire even inside TLS. | Accepted for now; a design decision for the owner. |

## What this audit does not cover

- The DTLS path and the UDP tunnel ports.
- Compromise of the key store on the server, which the secrets encryption addresses (see the
  internal review).
- Behaviour under load for the nonce cache (finding 2 is by reading the code, not measured).
- A third-party view. This is the team's audit; the external review (`docs/security-review-scope.md`)
  is still pending.
