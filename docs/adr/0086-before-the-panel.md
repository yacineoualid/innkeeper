# 0086. Before the panel: the host's own look on everything that strangers see, one door to come in by, and emails with one button

- **Status**: Accepted (2027-01-01). The owner asked for all the slices that are left to be drawn and then built, without waiting for a look in between. The screens are on the canvas.
- **Date**: 2027-01-01

## Context

Some pages are for people who are not in the panel, or not yet: the shop, an order, paying a bill by its link, signing in, lost passkeys, an invitation, cancelling a contract, withdrawing from one, reporting something, and the status page. Each was made when its part was made. They had our colours and not the host's, no way to the other pages, and a narrow column in the middle of a large screen.

They are also where the law looks. What stands right above the button of an order, what that button says, and the buttons for cancelling and withdrawing are not ours to make prettier.

And every email was plain text. That is honest and works everywhere. But what somebody has to do, such as opening an invitation, was an address of a hundred characters between two sentences.

## Decision

1. **All these pages have one frame**: the host's name with a door in their colour, the other language, light or dark, and at the bottom the links that the law asks for and where one can write to. Each brand has its own ([ADR-0067](0067-several-names.md)).
2. **The shop says what one gets, and how much**, by the month or by the year, with what each plan has in the same order. **An order is one page with four parts**: the site and its domain, who orders, how they pay, and the order itself. What is to be paid stands beside it from the beginning. After the order, the page is the door to the new account.
   - **What the shop promises is so.** What goes with each website is worked out from what is there: that one can bring a site, that WordPress is offered, that there is a place for copies. The drawing had a sentence about how fast everything goes. We cannot know that of somebody's server, so it is not there.
3. **Words that the law wants stay where they are, word for word**: the facts right above the button, the button's own words, *Cancel a contract* and *Withdraw from contract here* as buttons at the bottom of each page, and their forms. The host's texts are there for everybody, also while the shop is closed, as they hold for the customers ([ADR-0050](0050-when-somebody-does-not-pay.md), [ADR-0051](0051-the-shop.md)).
4. **There is one way in, and it says what happens next.** Signing in is one button. Whoever has lost their passkeys finds the way back right below it. An invitation says who asks somebody in, to what, and what they can do there and what not (`GetInvitationResponse.permissions`), before they make a passkey. These pages are in English and German, as the shop is, in the language of whoever reads. The panel stays English until P7 ([UI plan](../ui-plan.md), D9).
5. **Emails have two forms: the plain text as before, and one that looks like the host.** They say the same words.
   - The second form is made from the first, by the server. Nobody writes it, so the two cannot say different things.
   - **It has one button at most**, for what the email asks for. The email names it, or it is the first address *of ours* that ends a paragraph. An address of somebody else's is never a button, since strangers can write into some emails.
   - **Nothing is loaded from anywhere**: no picture, no font, no logo. Nobody learns from an email whether somebody has read it.
   - What a person of the staff writes by hand goes out as they wrote it, as plain text alone.
6. **The status page says how all is in one sentence, and how each part was for 90 days**, in the host's colour. A day counts as bad if something was wrong on it for five minutes. Work that was announced does not count. For a day before the server was there, the page says that nobody knows.
7. **All addresses stay**, and so do the forms' fields and what they send.

## Consequences

- The first pull request has what the server learns: the emails, the status page and the invitation. The shop comes in the second, and the way in with the law's pages in the third.
- No migration. An email that waits in the queue from before the update gets its second form without a button.
- The status page is still one file without anything from elsewhere, with rules for the browser that name its style by its hash. As the colour is part of the style, the rules are made for each brand.
- Whoever reads emails as plain text sees no difference.

## Alternatives considered

- **Templates for emails that the host can change**, as WHMCS has them. Every host would have to keep two forms in two languages in order, and with each new version of Innkeeper some would be wrong. Name and colour are what people recognise. It can come later for single sentences.
- **The logo in emails.** It is a picture: either it is loaded, which tells the sender who reads when, or it goes along with each email and shows as an attachment in many programs. The door with the first letter needs neither.
- **The order in four pages, one after the other.** It is what many shops do, and it hides what it costs until the end. On one page everybody sees all of it, and can still change the first answer.
- **A bar for uptime in per cent.** 99.98% says little to most, and it would be our own measurement about ourselves. What was wrong, and when, they can compare with what they noticed.
