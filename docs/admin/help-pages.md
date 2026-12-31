# Help pages

What many ask, you write down once. Your help pages are public, with a search, and your customers find them before they [ask you](support.md) ([ADR-0055](../adr/0055-answers-before-the-question.md)).

What is new, and not a question, is [news](news.md). What does not work stands on the [status page](status-page.md).

## Begin with those that Innkeeper brings

**Help pages and news** in the console has **Pages that Innkeeper brings…**. There are twelve, each in English and German, about what is the same with every host:

| | |
|---|---|
| Websites | Moving here, an error, a slow website, signing in to WordPress |
| Email | Phones and computers, an email that does not arrive |
| Domains | A domain that does not lead here yet |
| Files, databases and backups | Getting something back, uploading many files |
| Bills and contracts | Paying, a wrong bill, no money in time, the end |
| Signing in, and people | A lost passkey, others who help |

They become drafts. **Read each one before you publish it**, and change what is different with you, such as how one can pay. They name the buttons of the panel as they are. The panel is in English for now, and so are the names in the German pages.

After an update of Innkeeper, your pages stay as they are, also those that you have not changed. What is new comes to **Pages that Innkeeper brings…** only.

## Write one

**Write a page…** shows the text on one side and how it will look on the other. A title is best as somebody would say it who has the problem: *Your website shows an error*, and not *Troubleshooting*.

| You write | It becomes |
|---|---|
| `## Then` | A heading, and with `###` a smaller one |
| `- a point` or `1. a step` | A list |
| `**bold**`, `` `code` `` | **bold**, `code` |
| `[words](https://example.com)` | A link. To another of your pages: `/store/help/` and its name |
| Three backticks above and below | Text as it is to be entered |

**Add a picture…** takes one of up to 2.5 MB and draws it anew, so that nothing hidden in it goes along, such as where it was taken. Write in the square brackets what one sees there: that is for people who cannot see it.

- **Save** keeps a draft, which nobody sees but your staff. What is published already changes at once.
- **Save and publish** shows it to everybody. **For customers only** shows it to whoever is signed in.
- **Write it in German, too…** makes the same page in the other language. Whoever reads the other one gets the page all the same, with a word about it.

## From an answer to a page

If you have answered something in a [ticket](support.md) that others will ask, too, **Make it a help page…** under your answer begins a page with it. Nothing is kept or public before you save it. What the customer wrote is not in it, but your answer may have their name: take that out first.

## Where people find them

**While a customer writes a ticket**, up to three pages that fit their subject stand under it. In your answers you can [put in a link](support.md#answers-that-you-write-often) to a page.

At `/store/help` on your panel's address, such as `https://panel.example.com/store/help`. A link stands at the top of [the shop](shop.md). The pages are there also if you have no shop, or if it is closed. Search engines may list them, and not those for customers.

The search knows other forms of a word, finds the beginning of one, and puts a word in the title above one in the text. **Nobody writes down what people look for.**

## Whether they help

At the end of each page stands *Did this page help you?*. The list in the console shows how often each was read, and how many said that it helped. Who said so is not kept, and one connection counts ten times at most in a short time.

A page that is read often and does not help is worth an hour of yours.

## Who may do what

Owners, system administrators and the role *Support* write, publish and delete pages. The [audit log](staff-and-roles.md) has who published, changed or deleted one. There are no earlier versions of a page: copy its text before you change much.
