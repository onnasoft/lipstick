# Internal security review

Done by the project team, on the code as it stands. It does not replace the external review in
`docs/security-review-scope.md`: the reviewer wrote most of the code reviewed here, so it can miss
what the author takes for granted.

## Method

- `govulncheck` over every package (reachable and imported dependencies).
- Reading the code paths that authenticate, authorize or hand over a connection: tunnel setup,
  tunnel proofs and tickets, mux and relay nonces, admin login and sessions, visitor HMAC, the
  admin static files, the database backup, the secret key file, and the logs.
- Searching for SQL built from strings, for secrets written to logs, and for HTML injection in the
  panel.
- Tests for each finding that was changed.

## Findings and their state

| # | Where | Finding | Severity | State |
|---|---|---|---|---|
| 1 | dependencies | Eight reachable vulnerabilities in `golang.org/x/net` (HTTP/2 crash, memory and CPU exhaustion, header handling) and `golang.org/x/text` (infinite loop, panic), plus two in imported modules | High | Fixed: upgraded; `govulncheck` clean |
| 2 | `auth/admin_users.go` | Login answered faster for an unknown or disabled user than for a wrong password (the password check was skipped), so the timing revealed which admin names exist. Measured: 20 µs against 19 ms | Medium | Fixed: the check always runs, against a dummy hash when there is no account. Test `TestLoginTimeDoesNotRevealUnknownNames` fails on the old behaviour |
| 3 | `db/migrations.go` | Database backup files took the process umask (often world-readable). They hold domains, visitor users, request history and the audit log | Medium | Fixed: 0600 after `pg_dump`. Test `TestPostgresBackupFileIsOwnerOnly`. Not checked whether `pg_dump` already created the file as 0600 before this change |
| 4 | `Dockerfile` | Built with Go 1.25 while `go.mod` requires 1.26 | Low (build) | Fixed: `golang:1.26-bookworm`; image builds |
| 5 | `manager/mux.go`, `manager/cluster.go` | Mux and relay nonces are checked for age and for replay | — | Checked, no finding |
| 6 | `manager/hub.go` | Tunnel tickets: 16 random bytes, deleted on first use | — | Checked, no finding |
| 7 | `admin/web.go` | Static files: name must be a plain file in the embedded tree; `..` and `/` are refused | — | Checked, no finding |
| 8 | `admin/web/js` | No `innerHTML` or equivalent in the panel; the page CSP forbids inline scripts | — | Checked, no finding |
| 9 | logs | No API key, secret, password or proof is logged | — | Checked, no finding |
| 10 | `secrets` | The key file is created with 0600 and never overwritten | — | Checked, no finding |
| 11 | `manager/guard.go` | Visitor HMAC: timestamp window and a bounded nonce cache | — | Checked, no finding |
| 12 | `admin/sessions.go` | Lockout after five wrong passwords, per user name | Low | Open (see below) |

## Open items, and why they stay open

- **Lockout as a denial of service (12).** A caller can lock an admin name for 15 minutes by
  failing five times. The admin API listens on loopback only, so the caller must already be on the
  host. The alternative, a lockout per source address, is weaker against someone who can reach
  the host from another address. Decision left to the owner.
- **Tunnel setup sends the domain key on each setup.** `Authorization` carries the key over the
  TLS connection to port 5051. The reverse connections themselves never carry it. The client must
  check the server certificate (`ca` in its configuration); a client that skips that check can be
  sent its key by an impostor.
- **No idle timeout for admin sessions.** A session lives for 12 hours after login. Listed under
  "less urgent" in `product.md`.
- **Passthrough domains are not inspected**, by design. The panel warns about it.
- **Two-factor authentication for the admin panel** is not implemented (`product.md`, 3.7, item 3).

## Not reviewed in this pass

- The DTLS proxy and the UDP path (less test coverage than TCP).
- HTTP request parsing on the visitor side, beyond the guard and the timeouts.
- The client program and its handling of the local service's responses.
- `admin/console.go` (terminal password entry) beyond the call that reads it.
- Race conditions under load; the review was by reading and by the test suite, not by a race
  detector run over the whole server.

## Limits of this review

It was done by the same team that wrote the code, with the same blind spots. Its value is in
catching what the team can check cheaply: dependencies, timing, file modes, logs, and the paths
above. It is not a substitute for the external review.
