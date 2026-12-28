# Your website shows an error
Subject: sites

## Look what the website says

In the panel, open the project, then **Sites**, and **Logs** at the site. Choose **Error log** and **Errors**. The last lines mostly name the file that fails, and why.

## It has begun after an update of WordPress

In the project's section **Sites**, the site's part about WordPress has **Undo the last change**. It puts back the files and the database from before the last update that you made in the panel. What was written on the site since then is lost, such as orders and comments, so do it soon or not at all.

If one plugin is at fault, you can also go into its folder with **Browse files**, in `wp-content/plugins`, and give the folder another name. WordPress then goes on without it.

## It has begun after a new version of PHP

At the site, choose the earlier **PHP version**, and save. Then look for a newer version of the theme or plugin that the error log names.

## It says that it has no more memory, or that the time is over

Raise **Memory limit (MiB)** or **Execution time (seconds)** at the site a little. If that does not help for long, some plugin wants too much.

## It says that it cannot reach its database

Look under **Databases** whether the database and its user are there. A new password there has to be in the file with the website's settings, too, such as `wp-config.php`.

## Nothing helps

Put back the site as it was yesterday: see [Get something back from a backup](/store/help/get-something-back). Or ask us, and write since when it is so, and what you changed before.
