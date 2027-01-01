# Threat note: several names

**Date**: 2026-12-29. **Covers**: brands, their addresses, accounts, look, emails and name servers ([ADR-0067](../adr/0067-several-names.md)).

One control plane answers at several addresses. A browser holds these apart, but the control plane has to hold them apart, too: which brand a request is for decides who is signed in, what a link leads to, and whose name stands there. And the domain of a brand may belong to somebody whom the host does not control. So **we count on the domain of a brand being lost one day**: not renewed, taken over at its registrar, or kept by a partner in a quarrel.

## Whoever holds the domain of a brand

| Threat | Mitigation | Test |
|---|---|---|
| They put up a page of their own at its address, and the staff sign in there | A passkey of the first address works nowhere else, whatever a page asks for. The staff have accounts in the first brand only | `TestAccountsOfBrands`; `brands.sh brand-attacks` |
| They get into the console by way of the brand | At another address there is nobody with a role on the staff. The database refuses such a role, too | `TestNoRoleInAnotherBrand` |
| They get into its customers' accounts | **They can**, for customers of that brand: a page at its address may ask for its passkeys, and they get its emails. No other brand is touched. See [known gaps](#known-gaps-accepted-for-now) | — |
| Emails with links of the first brand go to them | A link leads to the address of the brand that the account belongs to | `TestOfABrand` in `internal/notices` |

## A request says that it is for another brand

| Threat | Mitigation | Test |
|---|---|---|
| A header such as `X-Forwarded-Host` or `Forwarded` names another address | Only the host of the request counts, which the edge checks. No field of any call says for which brand it is | `TestAccountsOfBrands`; `brands.sh brand-attacks` with six headers |
| Hands are shaken for one name, and the request is for another | The session has to belong to the brand of the address in the request, so nothing is won | `brands.sh brand-attacks` |
| A session of one address is used at another | It belongs to an account, and that to one brand. It is looked at with each request | `TestAccountsOfBrands`; `brands.sh brand-attacks` |
| An address that is no brand's shows the panel of the first | The edge has a list of names, and serves and gets certificates for these alone | `TestPanel` in `internal/edge`, `TestPanels` in `internal/edges`; `brands.sh brand-attacks` with a name below the brand's |
| A customer adds the brand's name as a site of theirs, and gets its visitors | No customer can have such a name, nor one below it, and a brand cannot take a name that somebody has | `TestPanelsOfBrands` |

## One brand tells of another

| Threat | Mitigation | Test |
|---|---|---|
| Somebody finds out at one address who is a customer at another | An address of an account counts within its brand. Signing in, the way back in, orders and invitations say the same as about a stranger | `TestAccountsOfBrands`; `brands.sh brand-attacks` asks with the address of the owner |
| An email names the first brand, as somebody forgot this text | Whoever sends one has to say for which brand, or it does not compile. One place gives it name, sender, answers and links | `TestAYear` reads the emails of a made-up year with two brands, `TestOrderAtABrand` those with a way in; `brands.sh brand-emails` looks through all headers |
| A page does | What the control plane writes into it comes from the address. The browser test looks through the pages of a second brand | browser test; `brands.sh brand-pages` |
| News, help pages, or the mailbox of the support do | They are for all, or for those that somebody ticked. A mailbox is one brand's unless somebody says otherwise | `TestForSomeBrands`, `TestTicketsOfABrand`, `TestOneAddressTwoBrands` |
| The page of a suspended site leads to the first | It leads to the address of the customer's brand | `TestSuspendedOfABrand`; `brands.sh brand-stopped` |

## What somebody uploads

| Threat | Mitigation | Test |
|---|---|---|
| A logo has a program in it | PNG and JPEG only. The server reads the picture, and writes it anew as PNG. It is served as an image and never as anything else | `TestPictures`; `brands.sh brand-pictures` with words behind the picture |
| A small file becomes a huge picture in memory | Its size is read first, and what is larger than the page allows is refused before it is read | `TestPictures` |
| A colour breaks out of the stylesheet | It is six digits, or it is refused. All else in the stylesheet is worked out | `TestLook` in `internal/brands` |
| A name breaks out of the page | It is escaped where it is written into a page, and an email's header | `TestPage` in `internal/brands`, `TestOfABrand` |
| Colours make a text unreadable, such as the price in the shop | Each role has its least contrast, whatever the colour is | `TestEveryColour` |

## Emails and name servers

| Threat | Mitigation | Test |
|---|---|---|
| **Strangers write into an email of ours, and it becomes a page with their button** | All words of an email are escaped. The button is for what our own code names, or for an address of ours, and never for another. An address of somebody else's stands there in full, so that one sees where it leads. What somebody of the staff writes by hand has no second form (ADR-0086) | `TestPage`, `TestAsks` |
| An email tells who has read it, and when | Nothing in it is loaded from anywhere | `TestPage` |
| The password of a brand's relay gets out | It is sealed for this brand, no page shows it, and it goes only to the relay and the user name for which it was entered | `TestSenderOfABrand`; `mail.sh` looks for it in a dump and in the journal |
| Whoever may change brands sends emails in the name of anybody | Only owners and administrators can. The relay decides for which domains it sends | — |
| Names are used for the name servers that do not lead here, and the domains are gone | They are refused until each leads to a server of ours | `TestNamesOfNameServers` |
| A name leads here on that day, and elsewhere later | The domains with these names are gone for as long. The owner of the name's domain can do that. A brand's page shows it with the next look | — |

## Known gaps (accepted for now)

- **Whoever takes over a brand's domain gets its customers' accounts.** It is so with every panel at a domain of one's own. Lock the domain at its registrar, let it renew by itself, and do not take a domain that is somebody else's without a contract about it. If it is lost, give the brand another address at once: this ends all sessions, and no old passkey works.
- **A brand is no secret.** Servers, certificates and bills connect it with the host. [The guide](../admin/brands.md#what-it-does-not-hide) says how.
- **The terms are the same for all brands**, and may name the first address.
- **Orders of strangers count together.** Who orders at one brand and is refused, is refused at the others, too: the signs of fraud are the host's, and not the brand's. The answer does not say why.
