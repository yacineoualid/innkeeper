# Harmful files

Whoever breaks into a site leaves something behind, so that they can come back: a small program among the pictures, or three lines in a file that nobody ever opens. Each night, the server looks for that in all projects. The design is in [ADR-0041](../adr/0041-harmful-files-and-advice.md).

A project's page **Security** has what it found, and **Look again now** has it look at once. Files that look harmful are on the lamp at its top, with **Set all aside**. Those that are only not as published are a line below it, as somebody may have changed them on purpose. If something is there, whoever may manage the project gets an [alert](monitoring.md#alerts), and so do the staff.

## What it finds

| | |
|---|---|
| **A file is not as its makers published it** | WordPress, plugins and themes are compared with what WordPress.org has of the same version |
| **A program is among a maker's files** | They did not put it there |
| **A program is among the uploads** | Only pictures and documents belong there |
| **It looks harmful** | It runs what a visitor sends, or code that is hidden in it. Or it hides which functions it calls, or is a picture with a program in it. This works for each PHP site, not for WordPress alone |
| **It is a false page** | It asks for a password, a PIN or a card, and has the name of a bank or a well-known firm in its title |

Plugins that are sold elsewhere, and themes that somebody made for you, are in no list. There, only the last two rows help. The page names them.

The files of [new customers](customers.md#new-customers) are looked through every hour.

## What to do

**If something looks harmful, somebody most likely broke in.** A file that is gone closes no hole, so do all of this. If the site already harms its visitors, [suspend the project](suspending.md#repair-a-site-that-was-broken-into) first.

**With a false page, do that at once.** Each hour that it is there, people give their passwords to somebody. Either somebody broke in, or your customer put it there on purpose. The latter is likely if there is nothing else on the site, and they are new. If the site really is that firm's, say so with **It belongs here**.

1. **Set the file aside.** The server keeps it for 90 days where nobody can run it. If it was a mistake, put it back.
2. **Put the original back**, for a file of WordPress, a plugin or a theme that somebody changed. It comes from WordPress.org, and the changed one is set aside.
3. **Update WordPress and all plugins**, and remove those that nobody needs.
4. **Change the passwords**: of all administrators of the site, and of its database. WordPress keeps the latter in `wp-config.php`.
5. **Look for administrators and SSH keys that nobody knows.**

The page has these steps, too, and keeps them there for a week after somebody set files aside.

With many files, it is safer to put back a [backup](backups.md) from before the first of them came. The list says when each last changed, and no program of the project can fake that. Then update at once, or the same hole is open again.

**If it is yours**, say so with **It belongs here**. The file is off the list until it changes. Who changed a plugin on purpose hears of it once this way. The next update of the plugin takes the change away.

## Good to know

- **It does not find everything.** A new kind of back door, or a harmful line in the database, can get past it.
- **It takes seconds**, as it only reads files that changed. The first time takes longer.
- WordPress.org hears which plugins are on the server. WordPress itself tells it that twice a day.
- Container apps are not looked at.

## ClamAV

For a server with 4 GB of memory or more, you can have [ClamAV](https://www.clamav.net) look as well: on the server's page, at **What it does → Viruses**. It is off until then.

**You do not need it to find harmful files in sites.** Nine of ten of its signatures are about Windows. So it finds what somebody put into a site for others to download, before Google does and warns all visitors.

It takes a gigabyte of memory while it looks, and 250 MB of disk. New files are looked at each night, and all of them once a month.

### For whoever looks after the server

`innkeeper-scan@PROJECT` reads the files, as a user of its own that sees the one home and has no network. `innkeeper-virus@PROJECT` is ClamAV, `innkeeper-virus-loose` is the same for files that people send to [your support](support.md#files), and `innkeeper-signatures` gets it new signatures. `journalctl -u` with one of these names says what went wrong. What was set aside is in `/var/lib/innkeeper/aside`.
