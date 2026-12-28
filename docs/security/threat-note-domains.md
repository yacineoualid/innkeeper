# Threat note: selling domains

**Date**: 2026-12-28. **Covers**: the host's accounts at registrars, finding, ordering, having, renewing, losing and moving domains ([ADR-0053](../adr/0053-domains.md); `internal/domains`, `internal/registrar`, `internal/shop/domains.go`, `internal/hosting/{registered,brought}.go`, `web/app/src/components/domains`, `web/app/src/shop/Domain*`). Whose DNS is whose here is in the [note about DNS](threat-note-dns.md), and who may order at all in the [note about strangers](threat-note-strangers.md).

## Assets

- **Customers' names.** Whoever has a domain has its site, its mail, and with the mail all accounts that send a new password there. Of all that a host looks after, a domain is the hardest to get back.
- **The host's money at the registrar**, and the password or key with which one spends it. What is registered or renewed cannot be given back, as a rule.
- **Who the holders are**: name, address, email and telephone number of each.
- **What people look for.** Many believe that names are bought away from under them.

Who attacks: somebody with a customer's stolen session who wants their name, a customer who wants somebody else's, somebody with stolen cards who needs many names for false pages, whoever steals the key of the account, and chance: an answer that is lost, a registrar who is away for days, a backup that is put back.

## Threats and mitigations

| Threat | Mitigation | Test |
|---|---|---|
| A stolen session moves a customer's domain away | The code to move it, the lock, the holder and the name servers need a passkey used in the last 10 minutes. All owners get an email before the code is there. Domains are locked from the beginning, where the registry has a lock | `TestMovesAway`, `TestOwnDomains`, `TestEveryMethodHasARule` |
| Somebody of the customer's who is no owner changes a domain | Only a customer's owners see and change its domains. Of the staff, only owners and those who do the billing can, and the customer's owners get an email about it | `TestEveryMethodHasARule`, the stranger test |
| A customer gets at somebody else's domain | Each is found by its ID and its customer together. The staff's lists are the staff's | the stranger test |
| Somebody orders or moves here a name whose DNS here is somebody else's, to get their mail | A name that somebody has at the registry cannot be ordered, and moves only with its code. Until it has moved, its DNS is made in no project if it leads here already and was not this customer's. Entries of others go only once the registry has the domain as this customer's, and never if they have mail for it | `TestMayBring`, `TestRegisteredFromOthers`, `TestZoneOfOthers` |
| Somebody enters a name before its owner registers it, and keeps it | Being registered here is a better proof than an entry. The entry goes, and whoever made it hears of it | `TestRegisteredFromOthers` |
| The staff give a domain to the wrong customer | If its name is in a project of somebody else, or of the host's, it cannot be given. Who gave it is in the audit log | `TestMayHave`, `TestDoesNotGive` |
| The password or key of the account is read | It is sealed like all secrets and bound to its row. Nobody can read it again, no error has it, and connecting needs a fresh passkey | `TestConnect`, `names.sh names-kept` |
| The code of a domain that moves here is read | It is sealed, too, and erased once the domain is here or the order is over. It is in no log and no email. The code of one that moves away is kept nowhere | `TestMovesHere`, `TestCodesAreForgotten`, `TestBringsADomain`, `TestMovesAway`, `names.sh names-code` |
| Something is paid twice at the registrar: a lost answer, two turns at once, a backup that is put back | It is written down first, then asked, then looked at. Nothing that costs money is asked for again without a look. After a restore nothing is asked for until somebody has said that the books are right | `TestScenarios` for both registrars, `TestLostAnswer`, `TestMoveUnsure`, `TestRenewsOnce`, `TestRestoredDomains` |
| A domain runs out although it is paid | It is compared each hour, and with the registrar's list each night. The staff hear ten days before of what is not renewed, a month before of too little money, and of a registrar who does not let Innkeeper in. In the first days Innkeeper gets it back by itself | `TestRenews`, `TestNoMoneyToRenew`, `TestLooksAtAll`, `TestComesBack` |
| Stolen cards buy names for false pages | Strangers get a domain only together with hosting. Names that false pages like wait for the staff, as other odd orders do. If the bank warns, the domain goes back to its registry at once, and nobody gets its code | `TestStolenDomain`, `TestStolenCardDomain` |
| A customer orders many names and pays none | Three at most whose first bill is not paid | `TestUnpaid` |
| Somebody has the host's account closed by asking for very many names | A limit for each network, and one for all together. Answers are kept for a minute | `TestManyNames`, `names.sh names-attacks` |
| Someone learns what people look for | No searched name is written down, neither in the database nor in the log. A name in a link to the order page is behind the `#`, which no browser sends | `TestFree`, `names.sh names-attacks` |
| Somebody ends a customer's domain on the page without a sign-in | It is suspended or goes back a day later at the earliest, and the owners get an email with a way to say no. A name that can mean two things ends neither | `TestWhichOfTheTwo`, `TestWithdrawsFromADomain` |
| A registrar's answer has something in it that harms the page or the log | Answers are read into fields of their kind, up to 16 MB. What the registry says is shown as text, and cut | `TestEnvelope`, `TestNoAnswer` |

## What the registrar hears

The name, the holder with all that the registry wants, the name servers and the key of the DNS. For names that somebody looks for: the name alone. Not who looks, and nothing of bills or sites.

## Known gaps (accepted for now)

- **No real registrar was behind the tests.** Both clients ask made-up ones, written after the references. So do the [server checks](../testing.md). Before anybody sells domains to customers, the same scenarios have to run with accounts for trying out at each, and one real domain has to go all the way.
- **Whoever controls the server has the account at the registrar.** Neither of the two has keys with fewer rights. Put in only as much money as a month needs, and have the registrar allow only the server's address.
- **A domain that moved here stays with a customer who withdraws**, at the host's cost for a year. Somebody could do that on purpose. It costs them the work, and the host about ten euros.
- **What a registry's lock is worth differs.** Many endings of countries have none. There, whoever gets the code moves the domain within minutes.
- **DNSSEC with OpenSRS** waits for them to take our kind of key. Until then such domains are not signed, and their page says so.
