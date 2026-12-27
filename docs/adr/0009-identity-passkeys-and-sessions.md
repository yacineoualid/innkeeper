# 0009. Identity: passkeys, sessions and first-admin setup

- **Status**: Accepted (2026-12-09). [ADR-0030](0030-the-exit-check-and-the-first-release.md) answers the open question at the end.
- **Date**: 2026-12-06

## Context

Plan §7.1 makes passkeys the main way to sign in, for admins, staff and customers, with one identity across the Admin console, the Customer panel and the storefront. The P0 exit criteria need a fresh server where the first admin is created with a passkey and then signs in. This touches sensitive code, so the decisions below come with a [threat note](../security/threat-note-identity.md).

## Decision

1. **One user table** for every person. Email addresses are unique, ignoring case (since [ADR-0051](0051-the-shop.md), decision 20: among those that somebody has shown to be theirs). Each user has a random 32-byte WebAuthn user handle, never the database ID, so passkeys reveal nothing about the database.
2. **Passkeys with [go-webauthn](https://github.com/go-webauthn/webauthn)**:
   - the relying party ID is the host name of the panel's public URL (`--public-url`); the allowed origins are that URL plus any configured extra origins (used for local development);
   - discoverable credentials and user verification are required, so sign-in needs no user name and works with passkey autofill;
   - attestation is not requested: any authenticator is accepted, and no device information is collected;
   - if a passkey's signature counter goes backwards (a sign of a cloned key), sign-in is refused and audited.
3. **Ceremony state** (the challenge between "begin" and "finish") is stored in PostgreSQL for 5 minutes, used once, then deleted. The number of open ceremonies is capped, so unauthenticated requests cannot fill the database.
4. **Sessions** are server-side:
   - the browser gets an opaque 256-bit random token in a cookie that is `HttpOnly` and `SameSite=Lax`; over HTTPS it is also `Secure` and named `__Host-ik_session` (on plain-HTTP `localhost`, `ik_session`);
   - the database stores only the SHA-256 hash of the token;
   - a session ends after 12 hours without use or 7 days in total, or when the user signs out; every sign-in creates a new token.
5. **Access rules live in the API contract.** A method option, `(innkeeper.options.v1.access)`, marks the few methods that anyone may call: the setup and sign-in methods, sign-out, and `SystemService.GetVersion` (so the CLI can check versions). Every other method requires a signed-in user. One Connect interceptor in the control plane enforces this, so a new method is protected unless it is explicitly made public. Roles and permissions will extend the same option when RBAC arrives.
6. **First admin**:
   - while no user exists, the control plane creates a one-time **setup token** (256 bits, stored hashed, valid for 24 hours) at every start, and logs the setup URL; `innkeeper-core setup-url` prints a fresh one; a new token cancels the unused ones;
   - the token travels in the URL fragment (`/setup#token=…`), which browsers never send to a server or in a `Referer` header;
   - the setup methods work only with a valid token and only while no user exists; creating the first admin uses the token, and also creates the host organization with the admin as its owner, in one transaction.
7. **Audit log**: an append-only table in which each event stores the SHA-256 hash of the previous one (a hash chain). A database trigger rejects updates, deletes and truncation, and a verification function finds the first broken link. Events are written in the same transaction as the change they describe.
8. **Later, in their own changes**: TOTP and recovery codes as fallbacks, more than one passkey per user, the list of sessions and devices, step-up for sensitive actions, API tokens for the CLI and integrations, and per-IP rate limits.

## Consequences

- Phishing-resistant sign-in from the first screen; no passwords to store or leak.
- Stolen database contents do not give access: tokens are hashed, and passkeys store only public keys.
- Sessions can be revoked at once, at the cost of one indexed database read per request.
- **Passkeys need a host name with a trusted certificate.** Browsers refuse WebAuthn on bare IP addresses and on pages with certificate errors. The installer must therefore give the panel a host name with a valid certificate before the first admin is created. This raises an open question for the owner (see below).

## Open question

How does a fresh server without its own DNS name get one? Options:

- **A.** Use the server's host name if it already resolves to the server (planned in §3.1).
- **B.** Fall back to an automatic name from a wildcard DNS service such as sslip.io (`203-0-113-5.sslip.io`), which Let's Encrypt can certify. It works with no setup, but depends on a third-party service.
- **C.** Allow TOTP for the very first sign-in, and ask for a passkey once a domain is set.

Recommendation: A, with B as the default fallback, and C later as an option for air-gapped installs.

## Alternatives considered

- **Passwords with TOTP**: familiar, but open to phishing and credential stuffing; the plan puts passkeys first.
- **Stateless tokens (JWT) instead of sessions**: no database read per request, but they cannot be revoked before they expire.
- **An external identity server** (Keycloak, Ory Kratos, Authentik): mature, but another service for small hosts to run, secure and update.
- **Ceremony state in memory**: simpler, but lost on restart and not shared if the control plane runs as several processes.
