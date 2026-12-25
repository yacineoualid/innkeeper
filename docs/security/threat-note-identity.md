# Threat note: identity and access

This note covers identity and access in the control plane:
- the setup token, first-admin creation, passkey sign-in, sessions and the audit log ([ADR-0009](../adr/0009-identity-passkeys-and-sessions.md));
- the panel's own address and the edge's door in the control plane ([ADR-0030](../adr/0030-the-exit-check-and-the-first-release.md));
- roles and permissions, staff invitations, step-up confirmation, passkey and session management, account recovery and the audit log view ([ADR-0010](../adr/0010-roles-invitations-and-account-security.md)).

It is listed for the external security audit.

## Assets

- Admin sessions: an admin controls every server and customer.
- The setup token: whoever uses it first becomes the owner of the installation.
- Invitation links: whoever uses one joins the staff with the role it names.
- Recovery links: whoever uses one adds a passkey to the account and signs in as that person.
- Roles: the owner role controls the staff, and so everything else.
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
| Filling the database | Ceremonies expire, expired ones are deleted, and at most 10,000 sign-ins can be open. Other kinds need a session or a link. Failed sign-ins are audited only when the passkey matches a known user, so anonymous callers cannot grow the audit log | `TestStrangersSignIns`, `TestSignInRejections` |
| A stranger begins sign-ins without end, so that nobody else can sign in | The oldest open sign-ins make room for new ones, instead of new ones being refused. To push out somebody's, a stranger has to begin 10,000 in the seconds that it takes to use a passkey, and the rate limit allows 30 at once from an address | `TestStrangersSignIns` |
| Using up the server's memory with large requests | Without a session, a request to the API may have 64 KiB, and is cut off beyond, whatever it says of its length. With one, a message may have 4 MiB. Uploads come in parts of 1 MiB | `TestStrangersSendLittle` |
| Flooding or guessing through the public methods | Anonymous calls to public methods (sign-in, setup, invitations, recovery) are rate limited per client address: a burst of 30, then one call every 2 seconds. IPv6 addresses count per /64. Signed-in calls are not counted. The table of addresses is capped, so a flood from many addresses cannot exhaust memory | `TestLimiterBurstAndRefill`, `TestLimiterKeys`, `TestLimiterForgetsIdleAddresses`, `TestLimiterCapsAddresses`, `TestInterceptorRateLimit`, `TestPublicCallsAreRateLimited` |
| Using a disabled account or a revoked session | Every request checks the session and the user's state; sessions end after 12 hours idle or 7 days | `TestDisabledUser`, `TestSessionTimeouts`, `TestFirstAdminThenSignIn` |
| A new API method left unprotected | Every method in the contract states its rule: public, any signed-in user, or a named permission. A method with no rule, or a permission the server does not know, is refused to everyone, and the server will not start | `TestRuleOf`, `TestRuleCheck`, `TestEveryMethodHasARule`, `TestInterceptorRefusesMethodWithoutRule`, `TestInterceptor` |
| A staff member does more than their role allows | The interceptor checks the permission before the handler runs. Roles are fixed in code and read with the session, so a role change applies at the next request | `TestInterceptor`, `TestRoles`, `TestInvitationNewAccount` (support cannot invite or read the audit log), `TestInvitationLifecycle` |
| An administrator raises their own role, or locks everyone out | Nobody can change their own role or remove themselves; the last owner cannot be demoted; only owners hold `staff.manage` | `TestTeamRules` |
| A stolen session cookie used to take over the account for good | Adding or removing a passkey, inviting staff, changing a role and removing a member need a passkey confirmation from the last 10 minutes (step-up). The confirmation must come from the session's own user, and from a ceremony that session started | `TestStepUp`, `TestStepUpErrorDetail` |
| A removed staff member keeps access | Removal ends all their sessions at once; their account stays, without a role | `TestInvitationLifecycle` |
| Somebody touches a project that is not theirs, by its ID or by the ID of something in it | The contract says what every ID in a request belongs to. Before a method runs, the interceptor finds the project of all of them; they must be in one, and the caller must have the method's permission there, from the staff, from the customer that has the project, or in the project itself ([ADR-0034](../adr/0034-customers.md)). The control plane does not start with a method that customers could call and that does not say it | `TestStrangers` calls every method of the contract with somebody else's IDs, alone and mixed with one's own; `TestCheckNames`, `TestAccess` |
| Trying IDs shows what others have | What is not one's own is answered as what does not exist, word for word | `TestStrangers` |
| Answers tell customers of the server or of the host's bucket | Such fields are marked in the contract, and emptied in answers to those who are not on the staff | `TestOneIsLetIn` |
| Somebody who lost their access goes on with what they have open | Terminals, uploads and downloads look every 10 seconds whether their person may still manage the project, and whether the session is good. Nothing typed or uploaded is taken from the first moment. A download link asks when it is used, too | `TestAccessEnds` (hosting, download), `TestWatch`, `TestAccess` |
| A customer keeps the control plane busy with calls | Each person who is not on the staff may make 200 calls at once, and 20 a second after that. Terminals and uploads have limits of their own | `TestPeopleLimit` |
| A customer takes a name below another's domain, and with a wildcard in its DNS gets visitors, a certificate and cookies meant for them | Names below, above, or kept for a removed project of somebody else are refused, with a lock so that two cannot both be first. Names such as `co.uk` count as nobody's. Staff see whose the other is, and can allow it; that a customer says so counts for nothing | `TestDomainsBeside`, `TestDomainsOfRemovedProjects` |
| A customer adds a domain of somebody who is not here yet | Not prevented: nothing proves whose a domain is, and the first one gets it. Without the DNS leading here they get neither visitors nor a certificate. Staff can remove it | – (operational) |
| An invitation link is intercepted or reused | A 256-bit token, stored hashed, sent in the URL fragment, valid 7 days and single use. A new invitation to the same address replaces the open one, and an owner can cancel it. An existing account can accept only when signed in with the invited address; a new account gets that address | `TestInvitationNewAccount`, `TestInvitationLifecycle`, `TestInvitationExistingAccount` |
| A ceremony for one purpose used for another | Each ceremony has a kind (sign-in, verify, add passkey, invitation, recovery), and a finish call takes only its own kind. A wrong attempt does not use the ceremony up | `TestPasskeyCeremonyKinds` |
| Losing the last passkey, or piling up passkeys | The last passkey cannot be removed; at most 20 per person. The browser is told which passkeys the account has, so one device does not register twice, and the server refuses a repeat | `TestPasskeyManagement`, `TestPasskeyLimits` |
| One user acting on another's passkeys or sessions | Passkeys and sessions are looked up with the caller's user ID; others' look not found | `TestPasskeyManagement`, `TestSessionManagement` |
| Account recovery abused | For staff, only someone with root on the server can make a recovery link (`innkeeper-core recovery-url`, which needs the database). It is valid 1 hour and once; a new one replaces the old. Recovery adds a passkey, ends every other session and makes other links useless, tells the person by email, and is audited with the number of sessions ended | `TestRecovery`, `TestRecoveryURL` |
| Somebody reads another's emails, and gets into their account with a link | Accepted for customers and guests, who can turn it off (ADR-0034, Q1). The link is valid 30 minutes and once, and a second email says that it was used, from where, and what to do. It never works for somebody who is on the staff, also if they joined it after the link was sent | `TestBackInByEmail`, `TestStaffGetNoLinks` |
| Somebody of the staff uses a look at a customer's panel to change something under the customer's name, or in secret | A look has the rights of the role read-only, and every method that changes something is refused, whatever the staff role allows. Beginning, reason and end are audited, and the customer's owners read them | `TestLook`, which calls every method |
| Somebody thinks that they only look, and changes something as staff, as the look was over | A call that belongs to a look which is over is refused, and never answered as to staff. The browser then leaves the look | `TestLook`, `look.test.ts` |
| A customer, or another of the staff, uses a look's ID | It belongs to the session that began it, and to somebody who still has the role | `TestLook` |
| Asking for a link shows who has an account | The answer is the same for every address, and comes before the address is looked up, so its time says nothing either | `TestBackInByEmail` |
| Somebody is flooded with emails, or their link is made useless by asking for another | Three emails an hour for an account. A new link leaves the others as they are, until one is used. Whoever asks is limited by address, as with all public methods | `TestBackInByEmail` |
| An administrator, or whoever reads the database, takes a link from a job | The job has only the ID of the request. The link is made when the email is sent, and only its hash is stored | `TestBackInByEmail` |
| A customer's owner opens another customer's projects through somebody who is with both | They can only have a link sent to that person's own mailbox. If the other customer turned the way back in off, only its own owners, or the staff, can do even that | `TestSendRecovery` |
| Somebody hides who they are, or has a stranger banned, by saying they come from another address | `X-Forwarded-For` is believed only on a Unix socket that takes connections from the edge's user and root alone, whom the kernel names. The edge replaces what a visitor sent; of several addresses the last one counts, which is the edge's own. On the ordinary listener, the header means nothing | `TestEdgeDoor`, `TestEdgeDoorRefuses`, `TestPanel` (edge); `guard.sh guard-attacks` |
| A banned address reaches the panel on port 443, which the firewall leaves open for the sites | The control plane turns it away at the edge's door, before anything else | `TestEdgeDoor`, `TestBanned` |
| A project's site below the panel's name asks browsers for the panel's passkeys | No site can have the panel's domain or one below it. A passkey's answer names the page that asked, and only the panel's own is taken | `TestPanelsDomain`, `TestSignInRejections` |
| A site under the same free name service uses a visitor's session | The cookie is `__Host-`, for the panel's host alone, and requests from another host are refused, also from one with the same ending | `TestSessionCookie`, `TestCrossSiteRPCRejected` |
| Whoever runs the free name service leads the panel's name to a server of theirs | Not prevented: they could get a certificate, and have people sign in there. The installer and the guide say so, and recommend a domain of one's own | – (operational) |
| Reading the audit log without the right | `ListEvents` and `VerifyLog` need `audit.read` (owner, system administrator, auditor) | `TestAuditService`, `TestInvitationNewAccount` |
| Tampering with the audit log | Hash chain, plus triggers that block updates, deletes and truncation | `TestDatabaseRejectsChanges`, `TestVerifyFindsTampering` |

## The panel on the internet

With [an address of its own](../admin/installation.md#the-panels-address), the panel is on the internet from the first minute. Names in certificates are public, so robots find a new one within minutes. What a stranger can reach:

| What | What it gives them |
|---|---|
| The web app's files | The same for everybody, and in the public repository |
| `/healthz` | "ok" |
| `GetVersion`, `GetSetupState` | The version, and whether there is an administrator already |
| Signing in, and the pages of setup, invitation and recovery links | Nothing without a passkey, or the 256 bits of a link |
| `Enroll`, for servers that join | It is on the agents' port, 8444, and needs a join token |

There is no password to guess, so robots that try passwords have nothing to try. What is left is a flood of requests. The limits above count per address, the edge refuses hosts that it does not serve, and Guard's bans apply at the edge's door too. A flood from very many addresses is not prevented: it slows the panel down, and the sites with it, as on any web server. The sites do not need the panel.

If you do not want it on the internet, `install.sh --local` leaves it on the server's loopback address, behind SSH.

## Known gaps (accepted for now)

- A database superuser can rewrite the audit log and recompute the chain. Shipping events to an external SIEM (plan §7.1) closes this.
- `SystemService.GetVersion` is public, so anyone can read the exact version, and see whether it is an old one with a known fault. Hiding it would not stop them from trying. Revisit when API tokens exist.
- Behind Innkeeper's edge, the IP address in sessions and the audit log is the visitor's. Behind another proxy in front of the edge or of the panel, it is that proxy's: there is no setting yet to trust one.
- On plain-HTTP `localhost` (development, or an SSH tunnel) the cookie cannot be `Secure`. The control plane refuses plain HTTP anywhere else.
- Invitation links are passed on by hand until the control plane can send email. Whoever holds a link for a new account can create it under the invited address, because the address is not confirmed separately. Send links over a channel you trust, and cancel any link that may have leaked.
- Recovery adds a passkey but does not remove the old ones, because the person may still hold some. After a recovery, they should remove the passkey they lost (the admin guide says so).
- Roles are fixed in code. Custom roles come later (ADR-0010).
- Rate limits are kept in memory, per control plane process, and use the visitor's address as the edge gives it. Behind another proxy, every caller shares the proxy's (see above). A caller with a made-up session cookie still costs one indexed database lookup per call before the limit applies.
