# Another registrar

Innkeeper sells [domains](admin/selling-domains.md) through Openprovider and OpenSRS. This is for whoever wants to write a third one, such as INWX, Hexonet or a registry of your country. How all of it works, and why, is in [ADR-0053](adr/0053-domains.md).

**Ask first**, in an [issue](https://github.com/yacineoualid/innkeeper/issues). Say which endings it brings that the other two do not have, or what is better about it. We look after each registrar for years.

## What a registrar does, and what Innkeeper does

A registrar registers names, and says how they are. It has no part in who pays, what a domain costs customers, or when it is renewed. So its own renewing is off, and it writes to holders only what the registry or ICANN wants.

If yours can only renew by itself, or only sells through its own shop, it does not fit.

## The interface

It is `registrar.Registrar` in [`internal/registrar/registrar.go`](../internal/registrar/registrar.go), and each method says what it has to do. In groups:

| Methods | For |
|---|---|
| `Account` | Is the password or key good, whose account is it, how much money is in it, and is it for trying out? |
| `Check`, `Endings`, `Fits` | Which names are free, what an ending costs and wants, and whether somebody can be the holder, before they pay |
| `Register`, `Move`, `Renew`, `Restore`, `GiveBack` | What costs money. Each is for one year |
| `Look`, `List` | How a domain is now, and all that are in the account |
| `HolderOf`, `SetHolder`, `Remind` | Whose it is, and the email with which holders confirm who they are |
| `SetNameServers`, `SetKeys`, `SetLock`, `Code` | Where it leads, the keys of DNSSEC, the lock, and the code to move it away |

## Seven rules

1. **What was asked for may have happened although no answer came.** Return `ErrLater` whenever nobody knows. Innkeeper then looks before it asks again. Never repeat a call that costs money inside your client.
2. **Never return `ErrLater` for a plain no.** There are errors for the noes that Innkeeper can do something about: too little money, a wrong code, a lock, somebody else has it. All others are `ErrRefused`, with the registrar's reason in the text, as people will read it.
3. **What the registrar cannot do, or does not say, is told**: `ErrCannot`, or an empty field. Make nothing up, not even a price.
4. **Its own day counts.** `Ends` is when the registrar has to know that a domain goes on. With some, that is days before the registry's.
5. **Whole numbers, with their currency** (`money.Amount`). Prices come as text and never become floating point.
6. **Turn off all that costs or tells more than was ordered**: renewing by itself, hiding the holder for a price, emails with the registrar's advertising, accounts for holders.
7. **No client library.** It is some twenty calls. Write them yourself, against a version of the interface that is pinned.

## Tests

**Write the registrar a second time, made up**, as [`openprovidertest`](../internal/registrar/openprovider/openprovidertest) and [`opensrstest`](../internal/registrar/opensrs/opensrstest) are. Write it from the reference, and not from your client. It takes the same calls, and refuses what the real one refuses. Behind it stands the [made-up world](../internal/registrar/registrartest/world.go) that all of them share, in which time goes by, domains run out, and answers are lost.

Then run `registrartest.Scenarios` against it. They are what each registrar has to do in the same way, and `Traits` is what may differ. With them, all tests of `internal/domains` can run against yours, too.

At last, try it with an account for trying out, and say in the pull request what was different from the reference. Something always is.

## What else it takes

- The kind in `internal/domains/registrars.go`, in the `RegistrarKind` of the contract, and in `web/app/src/lib/registrars.ts`, with what the page says about getting an account.
- What the holder agrees to, and the registrar's name as it has to be shown: `internal/domains/agreements.go`.
- A paragraph in the [guide](admin/selling-domains.md#your-account-with-a-registrar).
