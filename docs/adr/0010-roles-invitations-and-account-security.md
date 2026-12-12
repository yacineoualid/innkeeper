# 0010. Roles, staff invitations and account security

- **Status**: Accepted (2026-12-09)
- **Date**: 2026-12-07

## Context

ADR-0009 gave the control plane one signed-in user and a rule that every API method needs sign-in unless it is public. The next part of P0 (plan §11.3) needs:

- **staff**: more than one person in the Admin console, with roles (plan §7.1: owner, sysadmin, billing, support, read-only auditor);
- **account security**: more than one passkey per person, a list of sessions with remote sign-out, and a way back in for someone who has lost every passkey;
- **an audit log view** for the people allowed to read it.

These touch sensitive code, so the [threat note](../security/threat-note-identity.md) covers them too.

## Decision

1. **Permissions are named in the API contract.** A new method option, `(innkeeper.options.v1.permission)`, holds a permission such as `audit.read`. The control plane checks it for every call, in the same interceptor as the access rule. A method now says who may call it in one of three ways:
   - `access = ACCESS_PUBLIC`: anyone (the sign-in, setup, invitation and recovery steps);
   - `access = ACCESS_SIGNED_IN`: any signed-in user, for methods that read or change only the caller's own account;
   - `permission = "…"`: a signed-in user whose role grants that permission.

   A method that says none of these is **refused to everyone**, and a test fails for every such method and for every unknown permission name. A new method is therefore closed until it says who may call it. (ADR-0009 treated a method without an option as "any signed-in user"; this replaces that default.)

2. **Roles are built in for now.** In P0 every permission is checked against the caller's membership in the host organisation (the people who run the installation). The roles are:

   | Role | `staff.read` | `staff.manage` | `audit.read` |
   |---|---|---|---|
   | Owner | yes | yes | yes |
   | System administrator | yes | | yes |
   | Billing | yes | | |
   | Support | yes | | |
   | Auditor (read-only) | yes | | yes |

   Roles grant more permissions as features arrive. The role list comes from the API (`TeamService.ListRoles`), so the interface needs no change when custom roles arrive. Customer and reseller organisations get their own roles in P2; their methods will carry an organisation ID, and the check will use the caller's membership in that organisation.

3. **Staff join by invitation.** A person with `staff.manage` invites an email address with a role. The control plane returns a one-time link (`/invite#token=…`, 256-bit token, stored hashed, valid 7 days) for the inviter to send. There is no email delivery yet.
   - Someone without an account creates one with a passkey on the invitation page. The account's email is the invited address.
   - Someone who already has an account signs in on the same page, and their account must have the invited address.
   - Invitations can be revoked. A new invitation to the same address replaces the pending one.

4. **Safety rules for staff changes**:
   - nobody can change their own role or remove themselves, so nobody locks themselves out by mistake;
   - the last owner cannot be demoted or removed;
   - a role change applies from the person's next request, because roles are read with the session;
   - removing someone signs them out everywhere. Their account stays, without a role, so its history and passkeys remain, and they can be invited again.

5. **Step-up before sensitive actions.** A method option, `(innkeeper.options.v1.step_up) = true`, marks actions that need proof that the person is at the keyboard. These are:
   - adding or removing a passkey;
   - inviting staff, changing a role and removing staff.

   The caller must have used a passkey within the last **10 minutes**, either to sign in or to confirm. Otherwise the call fails with `PERMISSION_DENIED` and a `StepUpRequired` error detail. The web app then asks for a passkey (`AuthService.BeginVerification` and `FinishVerification`, which accept only the caller's own passkeys) and retries. A stolen session cookie on its own cannot add a passkey or invite an accomplice.

6. **Passkeys and sessions** (`AccountService`, the caller's own account only):
   - list, add, rename and remove passkeys; the last passkey cannot be removed;
   - list active sessions with their browser, IP address and last use; end one, or all except the current one.

7. **Recovery is in the hands of the server's administrator.** In this slice only root on the server can let someone back in, with `innkeeper-core recovery-url --email someone@example.com`. That command prints a one-time link (`/recover#token=…`, 256-bit, stored hashed, valid **1 hour**; a new link replaces the old one). Using it:
   - adds a new passkey;
   - ends all the person's other sessions and signs them in;
   - writes an audit event.

   Old passkeys stay listed, so the person can remove the lost ones. Self-service fallbacks (recovery codes, email links) come later, with email delivery.

8. **The audit log view** (`AuditService`, `audit.read`):
   - lists events newest first, with the actor's name;
   - pages by event ID;
   - can check the whole hash chain on request.

   Invitations, role changes, removals, passkey changes, session ends, verifications and recoveries are all audited, each in the same transaction as the change.

## Consequences

- Access to every method is visible in the `.proto` files and is reviewed with them. A forgotten rule closes a method; it never opens one.
- One database read per request still covers both the session and the role: the session query joins the host membership.
- Step-up adds a passkey prompt to rare, sensitive actions. With synced passkeys this is one touch or glance.
- Recovery needs shell access to the server. That suits P0, where every user is staff of a host who runs the server. Customers (P2) need a self-service path, which arrives with email.
- Invitation links must be passed on by hand until email delivery exists (P2).

## Alternatives considered

- **Permissions in Go code next to each handler**: easy to forget, and the contract would not show who may call what.
- **A policy engine (OPA, Casbin)**: powerful, but a new language and dependency for a rule that fits in a table.
- **Roles stored only in the database from day one**: needed for custom roles, but not before there is a screen to edit them. The API already returns roles as data, so moving them to the database later changes no client.
- **Recovery codes now**: they need a place to show and store them safely, and people lose them too; root recovery covers the P0 users with less code.
- **Step-up by signing in again**: simpler, but a shared computer could switch to a different account in the middle of a task. Verification accepts only the current user's passkeys.
