# Bring your website here
Subject: sites

Your visitors need not notice. Do it in this order, and end the contract with the old provider last.

1. **Save everything there.** You need the files of the website and, if it has one, its database. WordPress and most others have one. The old provider's panel has both, often as *backup* or *export*.
2. **Make a site here.** In the panel, open the project, then **Sites**. Choose the kind that you have, mostly PHP. Leave out the domain for now, or add it already: nothing changes for visitors before the domain leads here.
3. **Bring the files.** The section **Files and access** has **Browse files**, with a shortcut to the folder of the site. For many files, SFTP is faster: see [Upload many files](/store/help/upload-many-files).
4. **Bring the database.** Make one under **Databases**, with a user. Then open phpMyAdmin there, choose the database, and load your file under *Import*.
5. **Tell the website its new database.** It needs the name, the user and the password. In WordPress, they are in the file `wp-config.php`.
6. **Look at it before anybody else does.** **Open the preview** at the site shows it under an address that only leads here.
7. **Let the domain lead here**: see [Your domain does not lead here yet](/store/help/a-domain-that-does-not-lead-here).

Wait for some days until you end the old contract. Some visitors still land there for up to two days, and so do some emails.

If the emails of the domain are to come along, set up the mailboxes here first.
