# Threat note: sales

**Date**: 2026-12-26. **Covers**: products, prices, who sells, what customers have, and the host's terms ([ADR-0045](../adr/0045-products-prices-and-the-seller.md); `internal/money`, `internal/sales`, `internal/plans`). Nobody is billed yet: invoices, cards and the shop get notes of their own with their slices.

## Assets

- **The seller's details**, above all the bank account: customers will send money there.
- **What each customer pays.** It is between them and the host.
- **What was agreed**: at which price somebody took a product, and to which version of the terms they agreed. The host may have to show it in a dispute.

Who attacks: a customer who wants more for less or wants to know what others pay, somebody with a stolen passkey of the staff, and a host or customer who later says that something else was agreed.

## Threats and mitigations

| Threat | Mitigation | Test |
|---|---|---|
| Somebody changes the seller's bank account, and customers' money goes elsewhere | Only owners and *Billing* can (`sales.manage`), with a passkey used in the last 10 minutes. It is in the audit log. An IBAN's check digits are checked, against slips of the hand | `TestSeller`, `TestIBAN` |
| A customer reads what others have or pay, or that somebody else has another price | All of it is asked for by customer, and somebody else's does not exist for them. An answer to a customer does not say who on the staff agreed to a price, or how many others agreed to a text | `TestStrangers` with the whole contract, `TestWhoSeesPrices`, `TestTerms` |
| Members, guests, or staff without the right role read prices | `billing.read` is for a customer's owners, and on the staff for owners, *Billing* and auditors. For all others the prices are emptied before the answer leaves. A look at the panel as a customer sees it shows none either. A project's own backup, which more people can read, has no prices in it | `TestWhoSeesPrices` goes through eight roles; `TestOneIsLetIn` |
| A customer gives themselves a product, a lower price or an extra | They only read. Giving, agreeing on a price and ending are for `sales.manage` | `TestOneIsLetIn`, `TestStrangers` |
| A customer makes several projects with one product, by many calls at once | The place is looked for under the customer's lock, in the transaction that makes the project. An index of the database allows one project for each | `TestPlaceOfAProduct`, `TestPlacesAtOnce` |
| Extras, or a change of the plan, get a project past its limits | Extras are added in the one place that counts, on top of the plan. A project of a product keeps the product's plan | `TestWhatACustomerHas`, `TestPlaceOfAProduct` |
| A price is changed afterwards, by a fault or on purpose, and somebody owes what they never agreed to | A price is only ever ended, and a new one is for new customers. A trigger of the database refuses anything else | `TestPricesNeverChange` |
| A cent is lost or made when an amount is shared or multiplied | Whole numbers of the smallest unit, and one way to share, which loses nothing. Fractions are refused in these packages. An amount that is too big is an error, and does not wrap round | `TestShareLosesNothing`, `TestNoFractions`, `TestSums` |
| `1,190` is read as one euro nineteen, or as one thousand | What could mean two things is refused, and the page says how to write it | `money.test.ts` |
| Somebody says that they agreed to another text, or never did | A version never changes, and neither does who agreed, when, and from which address. A trigger refuses it. Agreeing takes a customer's owner who is signed in with their passkey, and the version's ID: if a newer one was published meanwhile, it is refused | `TestTerms` |
| The staff agrees in a customer's name | No role on the staff has `terms.agree`, and a look changes nothing | `TestOnlyCustomersAgree`, `TestLook` |
| A text of the host's carries something into a customer's browser | It is shown as text, with headings, lists and bold words. HTML stays what was typed, and links and pictures become words | `Terms.test.tsx`, `markdown.test.ts` |
| What was sold and agreed is lost when a customer is removed | A customer who has products cannot be removed. Who agreed to what stays, with the names of then | `TestCustomerWithProducts`, `TestTerms` |

## Known gaps (accepted for now)

- **Whoever controls the server controls the record.** The triggers keep faults and hands in the console from changing it, but root on the server can take them away. The [audit log](threat-note-identity.md) is chained, and has each version and agreement by its name and number, but not the text itself.
- **An owner's passkey is the customer.** Whoever has it can agree to terms, as they can remove projects. The host sees who it was, and from where.
- **What a customer had is gone with the customer.** Products that ended are removed together with the customer. From the invoices on (slice 3), what the tax office wants kept will be kept.
- **The list of usual texts is not legal advice**, and laws change. It needs a look with each release from `v0.3.0` on.
