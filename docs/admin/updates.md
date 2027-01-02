# Updates

Innkeeper tells you when there is a newer version of itself, and what it changes. Security fixes are the reason to look at this page often: only the newest version gets them.

## Hear of a new version

Open **Console → Updates**. It shows the version that runs, and the newest one if it is newer:

- **Holes that your version has** and the newer one has not. They are lit at the top, with the button that installs it. The console's first page shows these too, and administrators get an email, once and then once a week until the update is installed. Emails need an [email relay](setup-and-settings.md#email-relay).
- **What works differently**, what is mended and what is new.
- **Install … first**, if your version is too old to go to the newest one at once.

**Look now** asks at once.

### What Innkeeper asks, and how to turn it off

Once a day the main server asks GitHub which releases of Innkeeper there are. The question says nothing about you: not which version runs, and no number or name of the installation. GitHub learns the server's address, as every website does that you open. After an hour it asks again if there was no answer; the page then says why.

To stop it, turn off **Looking for updates**. Nobody tells you of security fixes then. You can still choose **Look now**, or have GitHub write to you: on [the repository's page](https://github.com/yacineoualid/innkeeper), choose **Watch → Custom → Releases**.

### Pre-releases

A version such as `0.2.0-alpha.1` is a pre-release. While one runs, the page shows newer pre-releases too. A version without such an ending hears only of others without one, so nobody gets into a pre-release by accident.

## Install it

Choose **Install …** on the page, and confirm. You need to be allowed to manage servers, and to use your passkey.

It takes about a minute for a server:

1. **Innkeeper backs itself up**, if there is a [place for backups](backups.md). You can leave that out.
2. **It looks** whether there is room, and whether a backup or another installation of packages is under way.
3. **It loads the release**, and the one that runs now for the way back. It checks that both are Innkeeper's own: that this project's release workflow on GitHub signed them.
4. **It installs.** The panel is away for some seconds, and the page waits for it. Your sites run on: visitors may notice a break of less than a second.
5. **It looks again**, for up to two minutes: all of Innkeeper must run in the new version, and every site that answered before must do so again.

Until step 4 nothing has changed, and whatever is wrong only ends the update. After that, **the version before comes back by itself** if something does not work.

While step 4 and 5 last, nobody can change anything in Innkeeper: going back would lose it. Signing in and looking work.

**With several servers**, the one with the panel comes first, then the others one by one. If the new version goes wrong on one, the rest stay as they are. A server without room, or that is not connected, is left out, and the page says so. **Bring to …** tries those again.

### When an update fails

You get an email, and the page says why.

- **Nothing was changed**: do what the page says, and try again.
- **It went back**: the version before runs, with its data. The charts begin anew, as their numbers are not in the copy of the database. If the reason does not tell you what to do, [open an issue](https://github.com/yacineoualid/innkeeper/issues) with it, and wait for the next release.
- **It needs attention**: the way back failed too. Your sites may run on all the same. Look on the server:

  ```bash
  systemctl status innkeeper-core innkeeperd innkeeper-edge
  ```

  ```bash
  tail -n 100 /var/log/innkeeper-update.log
  ```

  The packages of the version before are in `/var/lib/innkeeper/update/releases/`. [Go back by hand](recovery.md#a-copy-before-each-update) with them.

If the server is turned off during an update, it goes on within a minute after it is back.

### By command line

The page has the two commands behind **By command line instead**: first on the main server, then on the others.

```bash
curl -fsSLO https://github.com/yacineoualid/innkeeper/releases/download/v0.2.0/install.sh
```

```bash
sudo bash install.sh --version v0.2.0
```

It checks the signature too, and copies the database before it changes. But it does not look afterwards, and does not go back by itself.

You need this way for a server whose Innkeeper is older than 0.2.0-alpha.1, and for one that you built from source.

## A mirror instead of GitHub

If the main server cannot reach GitHub, set another address in `/etc/innkeeper/core.env`, and restart `innkeeper-core`:

```
INNKEEPER_RELEASES_URL=https://mirror.example.com/innkeeper
```

It needs two things there: `releases`, the answer of `https://api.github.com/repos/yacineoualid/innkeeper/releases`, and the files of each release in `download/v0.2.0/`. The list of known holes in WordPress comes from there, too: put `holes.json.gz` and `holes.json.gz.sigstore.json` of the repository's branch [`lists`](https://github.com/yacineoualid/innkeeper/tree/lists) into `lists/`, every three hours.

That is for the news. Where a server loads an update from is for its root alone to say, in `/etc/innkeeper/update.json` on each server:

```json
{"releases": "https://mirror.example.com/innkeeper/download"}
```

The signatures are checked all the same.
