# Trying the interface with people

Five people who have never run a website try the customer's side of the panel, for half an hour each ([the plan](ui-plan.md), decision D8). They show what our tests cannot: these know where to click. This is what to ask them, and what to write down.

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

## What we do with it

- **The aim of the plan**: at least four of five do the first three without help, one of them on a phone.
- What stops two or more people is mended before the next slice is built. What stops one goes on the list.
- We write down what we changed in the [status](STATUS.md). Different people try it again at the end, and then also two who run servers, once the host's pages are new, too.

The five sheets are enough as they are, also with half sentences. Nobody has to sort them.
