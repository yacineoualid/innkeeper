# Helping Innkeeper to read your cPanel archives

You have servers with cPanel, and think about moving them to Innkeeper one day. Then you can help, and make sure that yours will work. cPanel does not say in which form it writes its archives, and the people who build Innkeeper may not install cPanel to look. **You run a small program on backups that you have already, and send us its report.** The report says which files and fields there are, and never whose they are or what is in them.

It takes a few minutes of your time. The program needs about a minute for each 10 GB.

## What the program does, and what it does not

- It reads archives, and writes one report about all of them together.
- It changes nothing, unpacks nothing on the disk, starts no other program, and makes no connection. You send the report yourself, after you have read it.
- It reads them one after the other, with little memory.

## Run it

1. Get the program. It is one file, `ik-VERSION-linux-amd64`, at each [release](https://github.com/yacineoualid/innkeeper/releases). It needs nothing else, and works on old systems, too. [Check it](installation.md#how-the-download-is-checked) as you would check the installer, copy it to the server with cPanel, and call it `ik`:

   ```bash
   install -m 0755 ik-*-linux-amd64 ./ik
   ```
2. As root, let it read the folder with your backups. In WHM, *Backup Configuration* says which one that is; `/backup` is usual. At least five accounts should be in it, and more are better.

   ```bash
   unshare -n nice ./ik cpmove form -o report.txt /backup
   ```

   `unshare -n` starts it without a network, so you need not take our word that it sends nothing. `nice` lets everything else on the server go first.

   Of an account that is there more than once, only the newest archive is read. Archives that `pkgacct --split` has cut into parts are read as one, and so are the folders of incremental backups.

3. **Better still: let it compare.** WHM can list your accounts and domains. With these lists, the report also says whether Innkeeper has understood what it read.

   ```bash
   whmapi1 --output=json listaccts > accounts.json
   ```

   ```bash
   whmapi1 --output=json get_domain_info > domains.json
   ```

   ```bash
   unshare -n nice ./ik cpmove form -o report.txt -accounts accounts.json -domains domains.json /backup
   ```

   The lists stay with you. Delete them afterwards.

## Read the report

It is plain text. A few lines of one:

```text
cp/(user) > CONTACTEMAIL [all]: address (most), empty (few)
cp/(user) > "NEW_FIELD" [most]: yes
mail accounts/shadow [all]: (name) : hash, sha512-crypt : number of 5 digits : empty
compared with WHM > limit on space > agrees: all
```

- `(user)`, `(domain)` and `(name)` stand where a name was.
- *All*, *most*, *some* and *few* stand instead of numbers.
- **A word in quotation marks** is one that Innkeeper does not know, and wants to. It is written out only if at least five accounts have it, and if none of your accounts' names is part of it. Please look at these words. If one is a name, such as that of your firm, make the report again:

  ```bash
  ./ik cpmove form -hide acme -o report2.txt /backup
  ```

- `ik cpmove form -words` prints all words that a report can have otherwise.

## Send it

Send it to the person who asked you for it. It does not come into Innkeeper's public repository, and nobody writes down there whose it was. What we learn from it goes into the program that reads archives, and into made-up archives with which we test it.

If something in the report shows that we read your archives wrongly, we mend that, and may ask you to run the new version once.

## See also

- [Checking a single archive](cpanel-archives.md): what is in it, by name, for yourself.
- [The same for WHMCS](whmcs-form.md).
- [The threat note](../security/threat-note-cpmove.md): how the program protects itself from what is in an archive, and you from what could get into a report.
