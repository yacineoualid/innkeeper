# Threat note: identity, passkeys and sessions

This note covers the first identity slice: the setup token, first-admin creation, passkey sign-in, sessions and the audit log ([ADR-0009](../adr/0009-identity-passkeys-and-sessions.md)). It is listed for the external security audit.

## Assets

- Admin sessions: an admin controls every server and customer.
- The setup token: whoever uses it first becomes the owner of the installation.
- The audit log: the record that shows what happened after an incident.

## Threats and mitigations

| Threat | Mitigation | Test |
|---|---|---|
| Phishing for credentials | Passkeys are bound to the panel's origin; there are no passwords | Sign-in from a foreign origin is rejected |
| Someone else uses the setup URL first | A 256-bit setup token is required, stored hashed, valid 24 hours, single use; setup stops working once a user exists | Wrong, expired and reused tokens are rejected; setup fails after the first admin exists |
| Setup token disclosed in logs | It is written only to the service log (readable by root and the `adm` group) and printed by `innkeeper-core setup-url`, which needs database access | – (operational) |
| Session theft through cross-site scripting | `HttpOnly` cookie; a strict Content-Security-Policy with no inline scripts; React escapes output | CSP header test |
| Cross-site request forgery | Go's cross-origin protection rejects cross-site browser requests; `SameSite=Lax` cookies; Connect requires a JSON or Protobuf content type | Cross-site POST is rejected |
| Session fixation | Tokens are created by the server, and a new one at every sign-in | Sign-in sets a new token |
| Database leak | Session tokens and setup tokens are stored as SHA-256 hashes; passkeys are public keys | Stored values differ from issued tokens |
| Replay of a passkey response | Challenges are single use and expire after 5 minutes | A second "finish" with the same ceremony fails |
| Cloned authenticator | The signature counter is checked; a clone warning is logged and audited | – (synced passkeys report no counter) |
| Filling the database with open ceremonies | Ceremonies expire, expired ones are deleted, and the number of open ones is capped | Cap test |
| Using a disabled account or a revoked session | Every request checks the session and the user's state | Sign-out and expiry tests |
| Tampering with the audit log | Hash chain, plus a trigger that blocks updates and deletes | Chain verification and trigger tests |

## Known gaps (accepted for now)

- No per-IP rate limits yet on the public sign-in methods. Planned with the API gateway work; the ceremony cap limits the damage meanwhile.
- A database superuser can rewrite the audit log and recompute the chain. Shipping events to an external SIEM (plan §7.1) closes this.
- `SystemService.GetVersion` is public, so anyone can read the exact version. Revisit when API tokens exist.
- No step-up re-authentication for sensitive actions yet.
