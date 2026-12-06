# Threat note: identity, passkeys and sessions

This note covers the first identity slice: the setup token, first-admin creation, passkey sign-in, sessions and the audit log ([ADR-0009](../adr/0009-identity-passkeys-and-sessions.md)). It is listed for the external security audit.

## Assets

- Admin sessions: an admin controls every server and customer.
- The setup token: whoever uses it first becomes the owner of the installation.
- The audit log: the record that shows what happened after an incident.

## Threats and mitigations

| Threat | Mitigation | Test |
|---|---|---|
| Phishing for credentials | Passkeys are bound to the panel's origin; there are no passwords | `TestSignInRejections` (foreign origin), `TestCeremonyIsSingleUse` |
| Someone else uses the setup URL first | A 256-bit setup token is required, stored hashed, valid 24 hours, single use; a new token cancels the old one; setup stops working once a user exists; creating the first admin is serialised by a row lock | `TestSetupToken`, `TestSetupTokenExpiresBeforeFinish`, `TestSetupOnlyOnce` |
| Setup token disclosed | It is written only to the service log (readable by root and the `adm` group) and printed by `innkeeper-core setup-url`, which needs database access. It travels in the URL fragment, which browsers never send to a server or in a `Referer` header | – (operational) |
| Session theft through cross-site scripting | `HttpOnly` cookie; a strict Content-Security-Policy with no inline scripts; React escapes output | `TestHealthz` (security headers) |
| Cross-site request forgery | Go's cross-origin protection rejects cross-site browser requests; `SameSite=Lax` cookies; Connect requires a JSON or Protobuf content type | `TestCrossSiteRPCRejected` |
| Session fixation | Tokens are created by the server, and a new one at every sign-in | `TestSessionCookie` |
| Cookie overwritten from a subdomain | Over HTTPS the cookie is `__Host-ik_session`: `Secure`, `Path=/`, no `Domain` | `TestSessionCookie` |
| Database leak | Session tokens and setup tokens are stored as SHA-256 hashes; passkeys are public keys | `TestSessionCookie` |
| Replay of a passkey response | Challenges are single use (taken from the database before verification) and expire after 5 minutes | `TestCeremonyIsSingleUse`, `TestCeremonyExpires` |
| Cloned authenticator | If the signature counter goes backwards, sign-in is refused and an audit event is written | `TestClonedPasskeyRefused` (synced passkeys report no counter, so this rarely applies) |
| Filling the database | Ceremonies expire, expired ones are deleted, and at most 1,000 can be open. Failed sign-ins are audited only when the passkey matches a known user, so anonymous callers cannot grow the audit log | `TestCeremonyCap`, `TestSignInRejections` |
| Using a disabled account or a revoked session | Every request checks the session and the user's state; sessions end after 12 hours idle or 7 days | `TestDisabledUser`, `TestSessionTimeouts`, `TestFirstAdminThenSignIn` |
| A new API method left unprotected | Methods need a signed-in user unless the contract marks them public; the interceptor enforces this for every call | `TestAccessOf`, `TestInterceptor` |
| Tampering with the audit log | Hash chain, plus triggers that block updates, deletes and truncation | `TestDatabaseRejectsChanges`, `TestVerifyFindsTampering` |

## Known gaps (accepted for now)

- No per-IP rate limits yet on the public sign-in methods. Planned with the API gateway work; the ceremony cap limits the damage meanwhile.
- A database superuser can rewrite the audit log and recompute the chain. Shipping events to an external SIEM (plan §7.1) closes this.
- `SystemService.GetVersion` is public, so anyone can read the exact version. Revisit when API tokens exist.
- No step-up re-authentication for sensitive actions yet.
- The IP address in sessions and the audit log is the direct peer. Behind a reverse proxy it will be the proxy's, until trusted proxy headers are handled with the edge (ADR-0006).
- On plain-HTTP `localhost` (development, or an SSH tunnel) the cookie cannot be `Secure`. The control plane refuses plain HTTP anywhere else.
