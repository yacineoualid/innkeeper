# Webhooks

Another program can hear of it when something happens here: there is a new customer, a bill is paid, a backup failed. There are two ways.

- **A webhook**: Innkeeper calls an address of the program, within a second or two.
- **A list**: the program asks for what happened since the last time, with its [key](programs.md).

Both say **what happened, and IDs. There is nothing of people in it**: no name, no address, no sum of money. If the program wants to know more, it asks for it with its key, and gets what that key may see. So nothing of your customers' goes to an address that somebody mistyped.

This is for your own programs, and for those of your [resellers](programs.md#your-resellers-programs), who hear of their customers and their sales and of nothing else. You hear of their customers, too, and not of what they sell. Other customers cannot have webhooks.

## Make one

*Programs → Webhooks* is for owners. **Make a webhook…** asks for

| | |
|---|---|
| **Name** | For you, such as *Bookkeeping* |
| **Address** | Where the program listens. It says so itself, often under *Webhooks* or *Triggers*. It has to begin with `https://` |
| **It hears of** | Everything, or only what you choose |
| **It may be a machine in a private network** | Only if the program runs in your own network, such as at `192.168.1.20`. Resellers do not have this: theirs has to be on the internet |

**Then a secret is shown, once.** Copy it into the program. With it, the program can tell that it was your Innkeeper who called, and nobody else.

**Try it** sends an event of the type `trial`, and shows at once what came back.

## If something goes wrong

**What was sent**, under **More**, has each event of the last 30 days: what was in it, what came back, and why it did not arrive. **Send again** sends it once more.

- If the program does not answer with *all is well* (a number from 200 to 299) within 15 seconds, the event **comes again**: after 5 seconds, 5 minutes, half an hour, 2, 5, 10, 14, 20 and 24 hours. That is ten tries within a good three days.
- While an address fails, it gets **one try at a time**. The others are not held up by it.
- **After five days in which nothing arrived**, we stop, and all owners get an email. We also stop if the program answers with `410`, which means that it is gone. **Let it go on** begins again. What happened in between is not sent then, but it is in the list.
- If the program has a new address, write that here. We do not go where an answer sends us.

**New secret…**, under **More**, makes another one. For a day, we sign with both, so you can change it in the program without a gap.

## What is never called

You choose the addresses, and your server calls them. So that nobody can use this to reach into your network:

- Only `https`, with a certificate that is good. For a machine in your own network, add the certificate of your authority to the server's system.
- Private networks only if you have said so for that webhook.
- Never this server itself, but for port 443 at its public address. So a site that runs here can take webhooks. And never the addresses at which cloud providers tell a server about itself.

This is looked at when we connect. A name that suddenly leads somewhere else does not help.

## For whoever writes the program

A whole receiver to copy is in [examples/programs/webhook.py](../../examples/programs/webhook.py). It goes by [Standard Webhooks](https://www.standardwebhooks.com). There are [libraries](https://github.com/standard-webhooks/standard-webhooks/tree/main/libraries) for most languages which check the signature.

```http
POST /innkeeper HTTP/1.1
Content-Type: application/json
webhook-id: ec3058ce-5439-41e7-b2d6-9d2912adb8cb
webhook-timestamp: 1798464075
webhook-signature: v1,3gSpvBZ0sSgWiVNzNbnC/vXmCaGNVQ7fXq0Z4y0f8Rw=

{"id":"ec3058ce-5439-41e7-b2d6-9d2912adb8cb","type":"bill.settled","timestamp":"2026-12-28T13:21:15.666533Z",
 "data":{"id":"3b59551d-9fb6-4959-9f8c-1232fb6269f7","customerId":"467915ea-7684-4749-bd92-7f26250e9621","projectId":""}}
```

- `data.id` is the ID of what the type names before its dot: here, of the bill. `customerId` and `projectId` say whose it is. Each is empty if there is none.
- **Look at the signature first**, over the body as it came. Refuse what is older than a few minutes.
- **Answer at once**, and do the work afterwards.
- **The same event can come twice**, with the same `webhook-id`. Remember those that you have done.
- **Events can come in another order** than they happened. So ask for how it is now, rather than reckon with what the event says.
- Do not mind types and fields that you do not know. New ones come without notice.

### The list

`GET /api/v1/events` returns what happened in the last 30 days, the oldest first. The key needs *What happened: See*.

```bash
curl "https://panel.example.com/api/v1/events?after=ec3058ce-5439-41e7-b2d6-9d2912adb8cb" -H "Authorization: Bearer $KEY"
```

With `after`, you get all that came since the event with this ID. None is left out, also if two things happen at the same time. `more` says that there is more already.

If that event is not there any more, the answer is `404`: you have not asked for longer than 30 days, or Innkeeper was put back from a backup. Then look anew at what you follow, and begin without `after`.

### What there is

| Type | |
|---|---|
| `customer.created` | There is a new customer: the staff added them, or they ordered |
| `customer.changed` | A customer has another name |
| `customer.removed` | A customer is gone |
| `project.created` | There is a new project |
| `project.changed` | A project has other limits, or another plan |
| `project.moved` | A project is somebody else's now |
| `project.suspended` | A project is suspended |
| `project.resumed` | A suspended project runs again |
| `project.removed` | A project is removed from its server |
| `project.restored` | A removed project is back |
| `site.created` | There is a new site |
| `site.removed` | A site is removed |
| `site.restored` | A removed site is back |
| `order.waiting` | An order waits until the staff has looked at it |
| `order.accepted` | An order is accepted, and the customer has what they ordered |
| `order.refused` | The staff refused an order, or whoever ordered took it back |
| `order.lapsed` | Nobody paid an accepted order in time |
| `subscription.started` | A customer has something new of what you sell |
| `subscription.changed` | Another product or price took the place of what a customer had. The ID is that of the new one |
| `subscription.ending` | It is settled when something ends |
| `subscription.goes_on` | It does not end after all |
| `subscription.ended` | Something of what a customer had has ended |
| `bill.issued` | There is a new bill |
| `bill.settled` | Nothing is owed on a bill any more: it was paid, credited or written off |
| `bill.reopened` | Something is owed on a bill again, such as after a debit that the bank took back |
| `credit_note.issued` | There is a new credit note |
| `payment.received` | Money came in |
| `payment.taken_back` | A payment was none after all, such as one that the bank took back. The ID is that of the entry which says so |
| `refund.made` | Money went back to a customer |
| `domain.registered` | A customer has a domain through you: it is registered, or has moved here |
| `domain.renewed` | A domain is renewed |
| `domain.ran_out` | A domain ran out, and leads nowhere |
| `domain.recovered` | A domain that ran out is back |
| `domain.failed` | A domain could not be had |
| `domain.ended` | A domain is not with you any more |
| `ticket.opened` | There is a new ticket |
| `ticket.customer_wrote` | A customer wrote something more |
| `ticket.answered` | The staff answered |
| `ticket.closed` | A ticket is closed |
| `ticket.removed` | A ticket is deleted. Whoever has a copy deletes it, too |
| `backup.incomplete` | A backup lacks something |
| `backup.failed` | A backup failed |
| `alert.began` | Something is wrong |
| `alert.ended` | It is right again |
