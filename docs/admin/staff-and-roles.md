# Staff, roles and account security

This guide covers the people who run an Innkeeper installation: inviting staff, giving them roles, keeping passkeys safe, and getting back into an account after losing every passkey. The decisions behind it are in [ADR-0010](../adr/0010-roles-invitations-and-account-security.md).

You need to be signed in to the Admin console. Creating the first administrator is in [Create the first administrator](first-administrator.md).

## Roles

Every member of staff has one role. A role is a fixed set of permissions; custom roles come later.

| Role | See the staff | Manage the staff | Read the audit log | See jobs | Retry or cancel jobs |
|---|---|---|---|---|---|
| Owner | yes | yes | yes | yes | yes |
| System administrator | yes | | yes | yes | yes |
| Billing | yes | | | | |
| Support | yes | | | | |
| Auditor | yes | | yes | yes | |

What a role may do with servers, hosting accounts, backups and the rest is in the guide of each. The first administrator is an owner. Keep at least two owners, so losing one person does not leave nobody able to manage the staff.

The menu shows only the sections your role allows. Jobs are covered in [Background jobs](background-jobs.md), servers in [Servers](servers.md).

## Invite someone

You need the owner role.

1. Open **Settings → Staff**, and choose **Let somebody in…**
2. Enter the person's email address, say what they may do, and choose **Make the link**.
3. Copy the **invitation link** and send it to them over a channel you trust, such as your team chat. Innkeeper does not send invitations by email.

The link works **once**, for **7 days**. Inviting the same address again cancels the earlier link. Who is invited stands in the list. **Take back** ends the link. Anyone who has the link can use it, so take it back if it may have leaked.

The page says who asks them in, and what they can do there and what not. Then the person:

- **with no account yet**, enters their name and chooses **Make a passkey, and come in**. They join with the invited address and are signed in;
- **with an account already**, signs in with that account and chooses **Accept, and come in**. The account's email address must be the invited one.

## Change a role or remove someone

You need the owner role. Open **Settings → Staff**, and choose **Change…** beside the person.

- **Say what they may do**, and save. The change applies to their next request; they do not need to sign in again.
- **They do not work here any more** removes them. They are signed out everywhere at once. Their account stays, without a role, so the audit log keeps their name and you can invite them again later.

You cannot change your own role or remove yourself; ask another owner. The last owner cannot be given another role.

## Confirm it is you

Some changes ask for your passkey again if you have not used it in the last **10 minutes**:

- adding or removing a passkey;
- using another email address;
- inviting someone;
- changing a role;
- removing someone.

A box titled **Confirm it is you** appears. Choose **Use passkey** and confirm on your device; the change then goes ahead. This means a stolen session cannot be used to add the thief's own passkey or to hand out roles.

## Your passkeys and sessions

Open **Your account** from the menu under your name: at the bottom of the menu, and on a phone at the top right.

- **How you sign in.** That is with passkeys. Keep at least two, on different devices, such as your phone and a security key. Give each a name so you can tell them apart. You cannot remove your last passkey, and you can have up to 20. A device that already holds a passkey for your account cannot add a second one.
- **Where you are signed in.** Each browser that is signed in, with when it was last used and from which address. Sign out any you do not recognise, or choose **Sign out everywhere else**.

## Your email address

**Your account** shows it. Emails about your account go there, and customers and guests [get back in](customers.md#when-somebody-has-lost-their-passkeys) with it. With an [email relay](setup-and-settings.md#email-relay), you can use another one: enter it, confirm with your passkey, and open the link that goes there, in the browser in which you are signed in. The link holds for a day. If its mail is on one of your servers, the page says that one elsewhere would be safer: while that server is away, no link comes. The old address gets an email about it. Nobody can use an address that is somebody else's.

## Your data, and deleting your account

**Your account** also gives you a file with all that Innkeeper has about you, and deletes your account. [What that means](customers.md#when-somebody-wants-to-leave-altogether) is the same for staff and customers.

## Recover an account

If someone on the staff has lost every passkey, a person with root access to the server makes a **recovery link** for them. Staff get no link by email, as a mailbox must not open a whole server. [Customers and guests](customers.md#when-somebody-has-lost-their-passkeys) do.

```bash
sudo -u innkeeper innkeeper-core recovery-url --email grace@example.com
```

The link works **once**, for **1 hour**. Making a new one cancels the old one. Send it to the person over a channel you trust, after checking that it really is them who asks.

They open the link and choose **Make a new passkey**. Innkeeper then:

- adds the new passkey to their account;
- signs them out everywhere else;
- signs them in, on **Your account**;
- writes to their email address that this happened, if there is an [email relay](setup-and-settings.md#email-relay).

Their old passkeys are kept, because they may still hold some. They should remove the one they lost.

## The audit log

Owners, system administrators and auditors can open **Settings → What happened**. It lists every sign-in, failed sign-in, invitation, role change, passkey change, recovery, and job retried or cancelled, newest first. Choose **Show older ones** to go further back.

Each event holds a fingerprint of the one before it, so changing or deleting an event breaks the chain. **Check the log** reads the whole log and says whether it is intact, or where the chain first breaks. A break means someone changed the database directly; treat it as a security incident.

Customers do not read the log. What concerns their projects, they read in plain words under [What happened lately](../adr/0078-what-happened-lately.md), for 90 days.

## If something goes wrong

| Message | What to do |
|---|---|
| "This invitation link is invalid, expired or already used" | Ask an owner for a new invitation. |
| "An account with this email address already exists" | Sign in with that account first, then open the invitation link again. |
| "This invitation is for another email address" | Sign out, then sign in with the invited account. |
| "This device already has a passkey for this account" | Use another device or security key, or keep the passkey you have. |
| "Your role does not allow this" | Ask an owner for a role that includes it. |
| "This recovery link is invalid, expired or already used" | Ask the server's administrator for a new link. |
| `no account has this email address` from `recovery-url` | Check the address. A person who never joined needs an invitation instead. |
