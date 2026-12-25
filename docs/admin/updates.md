# Updates

Innkeeper tells you when there is a newer version of itself, and what it changes. Security fixes are the reason to look at this page often: only the newest version gets them.

## Hear of a new version

Open **Console → Updates**. It shows the version that runs, and the newest one if it is newer:

- **Security problems** that your version has and the newer one has not. The console's first page shows these too, and administrators get an email, once and then once a week until the update is installed. Emails need an [email relay](setup-and-settings.md#email-relay).
- **What works differently**, what is new and what is fixed.
- **Install … first**, if your version is too old to go to the newest one at once.

**Look now** asks at once.

### What Innkeeper asks, and how to turn it off

Once a day the main server asks GitHub which releases of Innkeeper there are. The question says nothing about you: not which version runs, and no number or name of the installation. GitHub learns the server's address, as every website does that you open. After an hour it asks again if there was no answer; the page then says why.

To stop it, turn off **Look for updates once a day**. Nobody tells you of security fixes then. You can still choose **Look now**, or have GitHub write to you: on [the repository's page](https://github.com/yacineoualid/innkeeper), choose **Watch → Custom → Releases**.

### Pre-releases

A version such as `0.2.0-alpha.1` is a pre-release. While one runs, the page shows newer pre-releases too. A version without such an ending hears only of others without one, so nobody gets into a pre-release by accident.

## Install it

Run the two commands on the page: first on the main server, then on the others. They look like this:

```bash
curl -fsSLO https://github.com/yacineoualid/innkeeper/releases/download/v0.2.0/install.sh
```

```bash
sudo bash install.sh --version v0.2.0
```

- An update takes some ten seconds. Your sites run on: visitors may notice a break of less than a second.
- The panel's address, the settings and the data stay.
- Before anything is installed, Innkeeper checks that the release is its own: that this project's release workflow on GitHub signed it.
- Before the database changes, Innkeeper makes a copy of it.
- If something does not work afterwards, [go back to the version before](recovery.md#a-copy-before-each-update).

A button that does this from the console is being built ([ADR-0033](../adr/0033-updates-from-the-console.md)).

## A mirror instead of GitHub

If the main server cannot reach GitHub, set another address in `/etc/innkeeper/core.env`, and restart `innkeeper-core`:

```
INNKEEPER_RELEASES_URL=https://mirror.example.com/innkeeper
```

It needs two things there: `releases`, the answer of `https://api.github.com/repos/yacineoualid/innkeeper/releases`, and the files of each release in `download/v0.2.0/`.
