# Your website shows an error
Subject: sites

## Look what the website says

In the panel, open the site. At the top stands since when it does not work, and what was changed shortly before. Below, **What it says** has its last error, and mostly the file that it comes from. **Read the log** shows more.

If it worked yesterday, **Go back to an earlier day** has it as it was then. All that was written on it since, such as orders and comments, is gone then. How it is now is kept for seven days.

## It has begun after an update of WordPress

On the site's page, the part about WordPress has **Undo the last change**. It puts back the files and the database from before the last update that you made in the panel. What was written on the site since then is lost, such as orders and comments, so do it soon or not at all.

If one plugin is at fault, you can also open the folder `wp-content/plugins` in the section **Files**, go into that of the plugin, and give it another name with **Rename, or move**. WordPress then goes on without it.

## It has begun after a new version of PHP

On the site's page, open **What it runs**, choose the earlier **PHP version**, and save. Then look for a newer version of the theme or plugin that the error log names.

## It says that it has no more memory, or that the time is over

On the site's page, open **What it runs**, and raise **Memory limit (MiB)** or **Execution time (seconds)** a little. If that does not help for long, some plugin wants too much.

## It says that it cannot reach its database

Look under **Databases** whether the database and its user are there. A new password there has to be in the file with the website's settings, too, such as `wp-config.php`.

## Nothing helps

Ask us, and write since when it is so, and what you changed before.
