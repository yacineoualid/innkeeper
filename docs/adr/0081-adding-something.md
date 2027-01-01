# 0081. Adding something: two questions, a small window, and what the server works out

- **Status**: Accepted (2026-12-31). The owner has seen the screens and the eight points below, and said to build them as drawn.
- **Date**: 2026-12-31

## Context

A new site asked for up to nine things: a name in small letters, a domain, whether `www.` goes with it, a kind, a PHP version, a folder, and for WordPress a title, a language, a user and an email address. Whoever has never had a website cannot answer half of them, and Innkeeper knows most of the answers. A shop, which is what many people come for, was nowhere in the panel at all.

Whoever has a website on their computer, from a friend or a tool that builds such, had to unpack it at home and upload it folder by folder, or learn SFTP.

And a domain was typed before anybody said what would become of it: whether it leads here, belongs to somebody else, or is one of the project's own sites.

## Decision

1. **A site has a page of its own with two questions**: what it shall be, and where people find it. A mailbox, a domain and a database get a small window over the page on which one is.
2. **What can be worked out is not asked.** It stands under *More*, so that one sees what it will be, and can change it there. Everything that the old forms had is still there.
3. **One sees it being made.** A step gets its check once the server says that it is done, and never because some seconds went by. Nobody has to wait: the page can be closed. Visitors come in when all of it is there. A certificate came with the first visitor before, or when the server looked at its sites, up to five minutes later. Now the page has the server ask the new site itself, as soon as its domain leads here. Before that nobody asks: a certificate cannot be had then, and Let's Encrypt [counts what fails](https://letsencrypt.org/docs/rate-limits/).
4. **A shop is a WordPress with WooCommerce in it.** The project installs both, in its cage, with the installer that there is for WordPress ([ADR-0027](0027-app-catalogue-and-wordpress.md)): WordPress first, then the plugin from WordPress.org, whose files are compared with the checksums there. The front page is the one with the goods. WooCommerce tells visitors that the shop is not open yet, until its owner opens it there. We turn that on: WooCommerce itself does it only when somebody first opens its administration, and until then visitors would find a shop without goods. This was planned for P6, and comes now.
5. **Files of one's own come as a folder or as a ZIP file.** Of a folder the browser makes a ZIP file itself, so there is one way for both. The upload is the one of the file manager ([ADR-0024](0024-ssh-files-and-terminal.md)), and the server unpacks.
   - **The agent does not open the file.** It runs itself anew as the project, in its cage, as it does for data from other servers ([ADR-0063](0063-from-a-running-server.md)). Whatever a file is made to do, it can do no more than a program of the project's own.
   - **It goes into a new site only**, one that has nothing in it but the page that says so. Nothing is ever written over.
   - **The folder with the first page is what visitors see**, however deep it is in the file: `index.html`, `index.htm` or `index.php`, the least deep one first. What lies beside that folder goes beside the site's, where no visitor gets it: the parts of a Laravel are there, with the passwords in its `.env`. What lies further away is left out, and named.
   - **All or nothing.** It unpacks beside what is there, and moves it into place once everything is written. If something goes wrong, the site is as it was before.
   - **What wants to go elsewhere is left out**: paths that lead out, links, and anything that is no file or folder.
   - A file has at most 50,000 files in it, and 20 GB once it is unpacked. The limits of the project hold besides.
   - Bringing code with Git stays in P6. Apps in Node.js and Python stay under *Apps*.
6. **One field for a domain.** The server says at once what would become of a name: that it is free, what it costs, that it leads here, where it leads instead and what to enter so that it does, that its DNS is here already, or why it cannot be. It goes by the same rules by which the site gets it a moment later, and keeps nothing of the look. That somebody else has it is said, and never who.
7. **If the plan is full, the page says so before anybody types anything**, with the next plan and its price.
   - **The window for a domain does the same for one that a project gets.** If it is free, it says what a year costs, and the order is on the next page: a small window has no room for all that somebody has to read before they pay. If somebody has it, it can lead here, or move here.
   - **A domain that leads here is taken in first and looked through afterwards.** Before, one compared a table of records and then added it. As nothing changes for anybody until its name servers are changed, the order does not matter, and the page of the domain can do all that the table could.
8. **A new mailbox gives all that one has to hand on with one click**, and a code for the camera of a phone.
   - **The code is the address of the page with the domain's settings** (`autoconfig.`, [ADR-0037](0037-mailboxes.md), decision 14), with the mailbox's address in it. The password is not in it: whoever takes a picture of a screen should not have it. An iPhone asks for it.
   - It is shown once others find that page. A code that leads nowhere would be worse than none.
   - The browser draws it, with some 250 lines of our own. No other service hears of the address, and no other program comes into the panel.
   - The domain gets its mail with its first mailbox. If its mail still arrives elsewhere, that is said, and nothing changes.

## Consequences

- The page that adds a site, and the windows, come with the next two pull requests of the slice. This one has what they ask the server for.
- A shop takes about 230 MB of disk with one language, and a WordPress alone 150 MB. In the development container it was there after 14 seconds.
- WooCommerce comes in the version of the day, as WordPress does. If it one day does not work with the WordPress of the day, a new shop says so and nothing of it is served, and other sites go on.
- The country and the currency of a shop are what WooCommerce begins with, until its owner answers its first questions there. They are asked before they can sell anything.
- Random files, broken in all kinds of ways, showed two faults before anybody else met them: one that has only folders in it kept the program busy for ever, and one with a folder called `index.html` left half of itself behind. After that, 83,000 of them left nothing wrong.
- What a project brings may be harmful. The nightly look for [harmful files](0041-harmful-files-and-advice.md) finds it as it finds what comes by SFTP.
- An upload that nobody unpacks, as they closed the page in between, stays in the project's home for a day at least. The next one takes it away.

## Alternatives considered

- **Unpacking in the browser**, and uploading file by file. It needs no program on the server. A WordPress has 4,000 files, and each would be a request and a line in the log. A page that is closed leaves half a site.
- **Unpacking with `unzip`** in the project's cage. It is there on every system. What it does with a link, a path that leads out or a name in other letters depends on its version, and it does not say how far it is.
- **Unpacking into sites that have files.** People would expect that, and also that it brings back what they had when it goes wrong. The file manager and SFTP are there for it, and backups.
- **A shop of our own.** It would be smaller and quicker than WooCommerce, and nobody would know it, nor find anybody who can help with it.
- **The WooCommerce version pinned in the catalogue**, as for the container apps. We would have to be quicker than those who break into shops. WordPress.org hands out the version that is safe today.
- **The password in the code**, so that a phone sets up all of it. The profile of an iPhone can have one. Then it would be in the address that the phone opens, and in the list of what its browser has opened.
- **A small window for a site, too.** It has two questions, but then one watches it for a minute, and it may have to wait for somebody else. That is a page.
- **Asking the country and the currency of a shop on our page.** Then our page would have the first questions of WooCommerce, and WooCommerce asks them anyway.
