# Trying the interface with people

Five people who have never run a website try the customer's side of the panel, for half an hour each ([the plan](ui-plan.md), decision D8). Then [two who run servers](#two-who-run-servers) try the host's side, and [five others](#the-second-time) the customer's once more. They show what our tests cannot: these know where to click. This is what to ask them, and what to write down.

It is about the pages, and never about the people. If somebody does not find something, the page is wrong.

## Who

- **Five people who have never made or looked after a website.** Not from IT, and nobody who has seen Innkeeper before. Different ages are good.
- **One of them, or better two, on a phone.**
- They read English. The panel has no other language yet.

## Before

Start the [show house](testing.md#the-show-house) on your computer. It has all pages with made-up answers, so nobody can break anything:

```bash
make show
```

Open http://127.0.0.1:5175/panel in a new private window for each person. They are Anna, who sells tulips. Load the page again between two people: what the last one did is gone then.

**For a phone**, have it in the same Wi-Fi, and start it this way. Whoever is in that network can open it then, so use your own one, and stop it afterwards.

```bash
make show SHOW_HOST=0.0.0.0
```

Then open `http://<the address of your computer>:5175/panel` on the phone. Buttons that copy something do nothing there, as browsers want HTTPS for that. Leave out the second task's last part on a phone.

## What to say first

> You are Anna. You have a shop for tulips, with a website, and this is the page of the company that runs it. All of it is made up, and nothing can break. I will ask you to do four things. Please say aloud what you look for and what you think. I do not help at first, because I want to see where the page is unclear. You can stop at any time.

Then be silent, also if it takes long. That is the hardest part. If they ask you something, ask back: "What would you expect?" Help only if somebody is stuck for two minutes and says so, and write down with what.

## The four things

Read each one aloud, and give it to them on a piece of paper. Do not say the words that stand on the buttons: that would be half the answer.

| | What you say | Done when | Good is |
|---|---|---|---|
| 1 | "There is a fair for tulips in spring. You want a website for it, which you will write yourself." | The page says that it is up | within 3 minutes |
| 2 | "Lea begins on Monday. She needs an email address. Then write her a message with all that she needs for it." | The mailbox is there, and what they would send her has the address and the password | within 3 minutes |
| 3 | "Yesterday you broke the first page of your shop. You want it as it was the day before." | They have chosen the day, and said yes | within 2 minutes |
| 4 | "You own `tulip-fair.example`. You bought it from another company years ago. Whoever enters it is to find a new website of yours." | The site is made, and they can say what they still have to do, and where | within 5 minutes |

After the fourth, ask: *"When would people see the new website?"* The answer is on the page: once the lines are changed at the other company.

## What to write down

One sheet for each person, with a number and no name. Do not film anybody, or only with their word for it, and delete it once we have read it.

| Task | Done alone, with help, or not | Minutes | Where they looked first | Where they stopped, and what they said |
|---|---|---|---|---|
| 1 | | | | |
| 2 | | | | |
| 3 | | | | |
| 4 | | | | |

Their own words are worth the most, such as "what is a domain?" or "is it done now?".

At the end, ask three things:

1. What was the hardest?
2. Was there a word that you did not know?
3. How sure were you that it had worked, from 1 to 5?

## Two who run servers

People who look after websites of others for their work, with cPanel, Plesk or by hand. They need an hour each, on a computer. They try the host's side: open http://127.0.0.1:5175/console for them, as in [Before](#before). Here they are Jonas.

> You are Jonas. You have a small hosting business, with three servers and 231 projects. It is Friday morning, you sit down with a coffee, and this is what you see. All of it is made up, and nothing can break. Please say aloud what you look for, and what you would do next if it were yours.

Give them two minutes to look around first. What they say about the first page then is worth as much as the tasks.

| | What you say | Done when | Good is |
|---|---|---|---|
| 1 | "What has to be done this morning, and in what order?" | They name the site that is down, and the customers who wait, without opening other pages first | within 1 minute |
| 2 | "Somebody at Café Lumen wrote that their page is white. Help them." | They have read what Innkeeper found, and either put the site back or answered | within 3 minutes |
| 3 | "Somebody ordered this morning, and it was held back. Is that one good? Decide." | They have said why, and accepted or refused it | within 2 minutes |
| 4 | "Harbour Books says on the phone that they will pay next week. When would their site stand still, and can you give them time?" | They can name the day, and have given more time | within 3 minutes |
| 5 | "One of your servers fills up. Until when do you have to do something, and what?" | They name the day, and one thing that helps | within 2 minutes |
| 6 | "Somebody calls, and only says that it is about `olive-and-salt.example`. Who is that, and does their site work?" | They name the customer, and say that it works | within 30 seconds |

Then ask them:

1. What would stop you from working with this all day?
2. What do you look for every day that you did not find?
3. With 2,000 customers in place of 16: on which page would you scroll too much?
4. What would you have to know before you move your own customers here?

They know other panels. If they say "in cPanel that is under…", write it down: many who come later will look there, too.

## The second time

The same again with **five other people** and the same four things, once what stopped the first five is mended. Nobody tries it twice: whoever has seen it knows where to click. For the two who run servers, once is enough, unless what they found changes a page as a whole.

**With a screen reader.** If you know somebody who uses one, ask them for the four things with their own computer and program. Our checks and Orca found what can be found without such a person. That is not the same.

## What we do with it

- **The aim of the plan**: at least four of five do the first three without help, one of them on a phone.
- What stops two or more of the five is mended, and then tried by others. What stops one goes on the list. Of the two who run servers, each counts.
- We write down what we changed in the [status](STATUS.md).

The sheets are enough as they are, also with half sentences. Nobody has to sort them.
