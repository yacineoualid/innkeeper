# Bring your website here
Subject: sites

Your visitors need not notice. End the contract with the old provider last.

## From a host with cPanel

All of it comes along by itself: files, databases, mailboxes with their messages, addresses and scheduled jobs.

1. **Have cPanel make a full backup.** Under *Files*, open *Backup Wizard*, then *Back Up* and *Full Backup*. Download the file. Its name begins with *backup-*.
2. In the panel here, open your empty project and choose **I have a site elsewhere**. Upload the file. If the connection breaks, choose the same file again, and it goes on.
3. **Read what comes along.** Then choose **Bring it here**.
4. **Look at your site.** The link to it is one that only you have. Then choose **Go live**.
5. **Change your domain.** The page says what to change, and where.

Close a shop there before you make the backup, so that no order is lost. If the page says that sites are brought here by us, write to us: we do it for you.

## From any other host

1. **Save everything there.** You need the files of the website and, if it has one, its database. WordPress and most others have one. The old provider's panel has both, often as *backup* or *export*.
2. **Make a site here.** In the panel, open the project, then **Sites**. Choose the kind that you have, mostly PHP. Leave out the domain for now, or add it already: nothing changes for visitors before the domain leads here.
3. **Bring the files.** The section **Files** begins in the folder of your site, or has it at the left. Drop the files there. For more than a thousand files, take SFTP: see [Upload many files](/store/help/upload-many-files).
4. **Bring the database.** Make one under **Databases**, with a user. Then **Look inside** opens phpMyAdmin: choose the database there, and load your file under *Import*.
5. **Tell the website its new database.** It needs the name, the user and the password. In WordPress, they are in the file `wp-config.php`.
6. **Look at it before anybody else does.** **Address**, on the site's page, has a **Preview**: an address that only leads here.
7. **Let the domain lead here**: see [Your domain does not lead here yet](/store/help/a-domain-that-does-not-lead-here).

If the emails of the domain are to come along, set up the mailboxes here first. Each can fetch its old messages.

Wait for some days until you end the old contract. Some visitors still land there for up to two days, and so do some emails.
