# Create the first administrator and sign in

Innkeeper has no passwords. Every person signs in with a **passkey**: a key kept by their phone, computer or security key, unlocked with a fingerprint, face or PIN. The first administrator creates theirs with a one-time **setup link**.

The [installer](installation.md) does the database and address steps for you, then prints the setup link: go to [Create your account](#4-create-your-account). Steps 1 to 3 are for installing by hand from the packages.

## Before you start

- **PostgreSQL 16** on the same server. On Ubuntu 24.04: `sudo apt install postgresql`. On AlmaLinux 9: enable the `postgresql:16` module stream, install `postgresql-server`, then run `sudo postgresql-setup --initdb` and start the service.
- **An address for the panel.** Browsers allow passkeys only on a host name with a trusted certificate (`https://panel.example.com`), or on `localhost`. A bare IP address does not work.

## 1. Create the database

The control plane connects over the local socket as the `innkeeper` system user, so it needs no password:

```bash
sudo -u postgres createuser innkeeper
```

```bash
sudo -u postgres createdb --owner innkeeper innkeeper
```

## 2. Set the panel's address

Edit `/etc/innkeeper/core.env`:

- Behind Innkeeper's edge, set `INNKEEPER_PUBLIC_URL=https://panel.example.com`, and `INNKEEPER_EDGE_PANEL=panel.example.com` in `/etc/innkeeper/edge.env`. Then restart both services. The edge gets the certificate.
- With a certificate of your own, set `INNKEEPER_PUBLIC_URL=https://panel.example.com:8443`, and set `INNKEEPER_LISTEN`, `INNKEEPER_TLS_CERT` and `INNKEEPER_TLS_KEY`.
- Without one, keep the defaults. The panel listens on `127.0.0.1:8443`, and you reach it from your computer through an SSH tunnel:

  ```bash
  ssh -L 8443:localhost:8443 you@your-server
  ```

  Then open `http://localhost:8443` in your browser.

## 3. Start the control plane

```bash
sudo systemctl enable --now innkeeper-core
```

At start, the control plane updates the database. While no administrator exists, it also writes a setup link to its log:

```bash
sudo journalctl -u innkeeper-core | grep setup_url
```

The link looks like `https://panel.example.com/setup#token=…`. It works **once**, for **24 hours**. Each restart, and each run of `innkeeper-core setup-url`, makes a new link and cancels the old one. To get a new link at any time:

```bash
sudo -u innkeeper innkeeper-core setup-url
```

Keep the link private: whoever uses it first becomes the owner of the installation.

## 4. Create your account

1. Open the setup link. The page welcomes you and asks for the language, then whether this is the main server. Choose **This is the main server**. For a server you want to add to another installation, the page explains how instead; see [Installation](installation.md#add-a-secondary-server).
2. Enter your name and email address, then choose **Create passkey and continue**.
3. Your browser asks where to save the passkey. Confirm with your fingerprint, face, PIN or security key.

You are now signed in to the Admin console, which opens the rest of setup. Your account owns the host organisation, and the setup link no longer works.

## Signing in and out

- Open the panel and choose **Sign in with a passkey**. You do not need to type your email address.
- **Sign out** is in the menu under your name (on a phone, your initials) at the top right of the Admin console.
- A session ends after 12 hours without use, or 7 days after sign-in.

## Next steps

- Answer the setup questions and finish setup. See [Setup and Settings](setup-and-settings.md).
- Add a second passkey on another device under **Your account**, so losing one device does not lock you out.
- Invite the rest of your team, and a second owner. See [Staff, roles and account security](staff-and-roles.md), which also explains how to recover an account.
- Back up `/var/lib/innkeeper/core/kek` with your database backups. The control plane makes this key file at its first start; see [Servers](servers.md#back-up-the-key-file).
- Add your other servers under **Servers**. See [Servers](servers.md). The installer has already added this one.

## If something goes wrong

| Message | What to do |
|---|---|
| "This setup link is invalid, expired or already used" | Get a new link with `innkeeper-core setup-url`. |
| "Passkeys work only on the panel's own address" | Open the panel at its host name over HTTPS, or at `localhost` through the SSH tunnel. |
| "The passkey request was cancelled or timed out" | Try again, and confirm the prompt within five minutes. |
| "This passkey may have been copied, so it was refused" | The key's signature counter went backwards, which can mean a cloned key. Contact the other administrators; the event is in the audit log. |
| The control plane does not start | Check the log with `journalctl -u innkeeper-core`. It must reach PostgreSQL, and `INNKEEPER_PUBLIC_URL` must be an HTTPS host name or `localhost`. |

Every setup, sign-in, failed sign-in and sign-out is recorded in the audit log, which owners can read under **Audit log**.
