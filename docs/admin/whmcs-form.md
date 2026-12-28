# Helping Innkeeper to read your WHMCS database

> **Please wait until you are asked.** We first want a lawyer to look at the terms of WHMCS. The program is here so that everybody can see what it does.

Innkeeper is to take over from WHMCS one day: your clients, what they have, what they owe, and what comes next. To build that, we have to know in which form WHMCS keeps it, for each of its versions. **You run a small program on a copy of your database, and send us its report.** It says which tables and columns there are and what kind of value stands there. It names nobody, and has no sums.

## Run it

1. Make a dump of the database, or take a backup that you have. The program reads what `mysqldump` and phpMyAdmin write, and WHMCS's own backups, also as `.gz` or `.zip`.

   ```bash
   mysqldump --single-transaction --no-tablespaces whmcs | gzip > whmcs.sql.gz
   ```

2. Get `ik`, as [for cPanel](cpanel-form.md#run-it), and let it read the dump without a network:

   ```bash
   unshare -n ./ik whmcs form -o report.txt whmcs.sql.gz
   ```

3. Read the report, send it to the person who asked you for it, and delete the dump if you made it only for this.

**Never send the dump itself to anybody, nor `configuration.php`.** The key in that file opens everything that is encrypted in the database. We never need either of them.

## Read the report

A few lines of one:

```text
tblclients: 1,000 to 10,000 rows
    firstname, text: word of up to 8 letters (most), word of up to 16 letters (some)
    status, enum: Active (most), Closed (some), Inactive (few)
    credit, decimal: number with 2 decimals (all)

Do the sums fit together?
    the total of an invoice is its subtotal and taxes, less the credit: all
```

- Only tables of WHMCS itself are named, which begin with `tbl`. Of tables that modules have made, it says only how many there are.
- What stands in a column is never written out, unless it is a word of WHMCS's own, such as `Active` or `Monthly`. `ik cpmove form -words` prints the list of these words.
- Numbers are given in steps, such as *1,000 to 10,000*.
- The last part says whether we understand what the columns mean. If it does not say *all*, that is what we want to know most.
