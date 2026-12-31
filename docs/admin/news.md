# News

Something that many should know, such as a new version of PHP, a holiday, or an hour in which a server is away ([ADR-0055](../adr/0055-answers-before-the-question.md)). It is under **Help pages and news → News** in the console, beside the [help pages](help-pages.md). For what does not work, and for work that you plan, there is the [status page](status-page.md).

## Write it

**Write news…** asks

- **for whom it is**:

  | | Who reads it, and where |
  |---|---|
  | *Everybody, in the shop too* | At `/store/news` on your panel's address, in the feed, and in the panel |
  | *Your customers* | Whoever is signed in, in the panel |
  | *Those on* a server | Whoever has a project on that server, or works on one, in the panel. By email too, if you want |

- **what it says**, in English, German or both. Whoever reads the other language gets the one that is there. The marks are those of [help pages](help-pages.md#write-one);
- **when it is shown**: from now on, from a time, or not yet. It can end by itself, too. Times are those of your computer's time zone.

You see how it looks beside the form.

## What your customers see

**On the first page of the panel stands what is new**, until somebody says that they have read it. Whoever has their account for less long than the news is not bothered with it. All of it is under **News**, on the panel's page **Help**.

`/store/news` is there also if you have no shop, or if it is closed. Search engines may list it. Programs that read feeds find `/store/news.xml`, which has what is for everybody.

## By email

Only news for those on one server can go out by email. It goes **once**, as soon as it is shown, to the owners of each customer with a project there, in the language of their bills. They get it whichever emails they chose, as it is about what they pay you for.

That is why the page asks you to say that **there is no advertising in it**. Your customers have not agreed to get that by email. Other products, offers and asking for a review are advertising in many countries, also at the end of a letter about something else. For newsletters, use a program that keeps proof of who agreed.

- If there is no [relay for emails](first-server.md), or if it cannot take any for a day, no email goes out. The list says so.
- Once it is out, you can mend its words. That changes it in the panel only. For others, write it anew.

## Who may do what

Owners, system administrators and the role *Support*. The [audit log](staff-and-roles.md) has who saved or deleted news, and to how many customers it went.
