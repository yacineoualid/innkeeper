# 0082. The rest of the customer's pages: one place for each thing, and what comes next

- **Status**: Accepted (2026-12-31). The owner has seen the screens and the ten points below, and said to build them as drawn.
- **Date**: 2026-12-31

## Context

Home, one site, *Find or do* and adding something are new. Behind them the pages were still those that came with each feature: mailboxes behind the domain that they are under, with six buttons for each; a domain on three pages, one for its registration, one for its DNS and one for its mail; the files behind a button, with three boxes below it; guests under *Files and access*, and everybody else under *People*. Forms stood open and empty where nobody had asked for one.

Some questions that people have were answered nowhere. When does the next bill come, and how much is it? What happens if I do not pay this one? How far back do my backups go? What will I lose if I go back to Tuesday? Where is that file? Which site needs this database, before I delete it? The host could see some of it, and the customer none.

## Decision

1. **Each thing has one place.** A domain is one page: where it leads, its mail, its records, whose it is and until when. *Registered domains* leaves the menu. Guests are under *People*, with everybody else who gets in. *Files and access* is *Files*.
2. **A page begins with the things themselves, and says in its first line how they are.** One of them opens at the side, and the list stays; on a phone it is a page of its own. A form comes when somebody asks for it. What deletes stands last.
3. **DNS is in words**: the site, the mail, and what others look up. The records are one click away, with all that one can do to them today.
4. **Files opens with the files.** One can look for a file by its name, see a picture, and take a folder along as one ZIP file.
   - **The project does the looking and the packing itself**, in its cage, with its own processors and memory, as it does the unpacking ([ADR-0081](0081-adding-something.md)). The agent starts itself anew as the project and passes on what that says. So nobody finds or takes what they could not read over SSH.
   - A search takes 20 seconds at most and names 200 files, those that fit best first. It reads names, and not what is in the files.
   - A folder comes with up to 4 GiB and 100,000 files. What it has is counted before the first byte is sent, as a browser cannot be told of a mistake afterwards. Links are left out, as they can lead anywhere.
   - A picture of up to 8 MiB is read as the editor reads a file, and the browser shows it from its memory. There is no address under which the panel would serve what a customer has uploaded.
   - **There is no bin.** Deleting deletes. Where a backup of the last night has the file, the page says so, and leads there.
5. **Backups begin with a day.** Beside it stands what happened since then, from the list of [what happened lately](0078-what-happened-lately.md): all of that would be gone from what one brings back. Customers learn how long backups are kept. Where they are kept stays the host's business, but for whether it is another disk than that of the project.
6. **Security is one page**, with what was looked at, and with the switches of each site that keep others out.
7. **What somebody may do is said in words**: *Everything, and the bills*, *Everything, but not the bills*, *Only look*, and *Only the project X*. The roles behind them stay ([ADR-0034](0034-customers.md)).
8. **A customer sees the next bill before it comes**, and what comes of one that is late.
   - `AheadService.ReadAhead` works the bills out with the code that writes them, for 13 months, so that somebody who pays once a year sees one as well. It is the promise of nobody: it says what will be if nothing changes, with the tax of today.
   - Of a late bill it says when we try the card again, when the project stands still, and when it ends. If no letter has gone out yet, it is the day that the next letter will say. The days are counted by the rules of [ADR-0050](0050-when-somebody-does-not-pay.md) and nowhere else.
   - It says nothing where nothing happens by itself: if somebody writes the bills by hand, or if letters are off.
   - Why the staff gave more time, or leave somebody out, and what keeps us from suspending anybody today, is the staff's. The customer only reads until when they have time.
9. **Help has one field.** While one types, the pages of the host's help that may answer it come below it. Only then comes the button with which one asks a person.
10. **The panel says which site uses which database.** The server looks for the names of the project's databases in the settings of its sites: `wp-config.php`, `.env` and files with names of that kind, up to four folders deep. It knows it of a site that somebody has brought, as well as of one from the catalogue.
    - It is a look, and not something that we keep: the settings are the customer's, and they change them when they like.
    - It is said as *for the site Shop*, and where it finds none, as nothing: a program can have its settings where we do not look.

## Consequences

- The first pull request of the slice has what the server learns; the pages come with the next ones. Nothing uses it yet.
- Two more requests go to the agent: files by a name and a folder to pack are kinds of a `FileRequest`, and which sites use which databases is one of its own. An older agent says that it does not know them, and the pages do without.
- On each day of a made-up late bill, from the first to the one on which the product ended, what the customer reads is what then happened. A test goes through all of them.
- The first letter about a late bill said the day before. Now it stands in the panel from the first day on which the bill is late, and stays there: a letter gets lost, or goes to somebody else.

## Alternatives considered

- **A list of all names of files in the database**, for a search that is there at once. A project can have 100,000 files, which change by themselves. It would be out of date, and it is a second place in which names of customers' files lie.
- **Searching over SFTP**, with the connection that the file manager has. It needs a request for each folder. The helper needs none, and packing goes the same way.
- **An address for pictures**, with which a page could show many of them, small. Whatever is served under the panel's own address can do more than a picture should. It would need an address of its own, such as the previews of sites have.
- **A bin.** It takes room that the customer pays for, and somebody has to empty it. What is in it is not where people look for it a month later: in the backup.
- **Showing the letters** that will come of a late bill, instead of what happens. Nobody asks for the letters.
- **Asking which database a site uses** when a site or a database is made. For what is there already nobody would answer it, and it would be wrong after the first move.
