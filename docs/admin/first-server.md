# Your first server

This guide goes from an empty server to four apps with HTTPS and nightly backups: WordPress, a Laravel app, a Node.js app and an app from a Compose file. It takes about 15 minutes, most of it reading. Innkeeper's own [exit check](../testing.md#the-exit-check) goes the same way before every release.

**Innkeeper is an alpha.** Read [what that means](../alpha.md) first: use it for your own sites, on one server, with backups somewhere else.

## 1. Get a server

Rent one from any provider, or use a machine of your own that the internet can reach:

- **Ubuntu 24.04** or **AlmaLinux 9**, freshly installed, with nothing else on it;
- 2 processors, **4 GB of memory** and a disk of 40 GB are a good start. 2 GB of memory is the least;
- a public IPv4 address, with ports **80** and **443** open in the provider's firewall, and 22 for yourself.

You also want a place for backups that is **not** this server: a bucket of any S3-compatible storage. You can start with a directory on the server and change it later.

## 2. Give it a name

Skip this if you have no domain: Innkeeper gives the panel and the sites [free names](installation.md#the-panels-address) then.

With a domain, add two DNS records at its provider, both of type `A`, with the server's IPv4 address:

| Name | What for |
|---|---|
| `panel.example.com` | The panel |
| `*.example.com` | Your sites, such as `press.example.com`. Or add a record for each site later: the panel tells you which |

If the provider's list has an `AAAA` record for one of these names, make sure that it has the server's IPv6 address, or delete it.

## 3. Install Innkeeper

Sign in to the server as root, download the installer, and run it:

```bash
curl -fsSLO https://github.com/yacineoualid/innkeeper/releases/latest/download/install.sh
```

```bash
sudo bash install.sh --domain panel.example.com
```

Without a domain, leave out `--domain`. It takes a minute or two. The last thing it prints is a link: open it in your browser.

If something is wrong, the installer says what, and changes nothing that it cannot repeat. Run it again once that is mended. The [installation guide](installation.md#if-something-goes-wrong) has a list.

## 4. Make your account

The link leads to two short pages, then asks for your name, your email address and a **passkey**. A passkey is made by your phone, your computer or a security key, and replaces a password.

Add a second one on another device soon, under your name, in **Your account**. If you ever lose all of them, [root on the server](staff-and-roles.md) can let you in again.

## 5. Answer the questions

The console now asks a few questions. For your own server:

| Step | Answer |
|---|---|
| Purpose | *My own apps and sites* |
| Hosting model | *Manage only this server* |
| Roles of this server | Leave them as they are |
| Server identity | Leave it as it is. If the IPv4 address is empty, enter the one your provider shows |
| Email | Optional, and worth it: with a [relay](setup-and-settings.md#email-relay), Innkeeper writes to you when a site is down, a disk fills up or a backup fails |
| Backups | *An S3-compatible bucket*, or *A directory on this server* to begin with |
| AI | *None* |

Choose **Finish setup**. Then do one more thing at once: under **Settings → Innkeeper itself**, choose **Download the recovery kit**, and keep that file away from the server. [Without it](recovery.md), nobody can open the backups once the server is lost.

## 6. Make a project

Choose **Projects**, enter a name such as `shop`, and choose **Create project**. A project is a user on the server with its own files, limits and databases. What runs in one cannot reach the others. Put things that belong together in one project, and others in projects of their own.

It has [several sections](hosting-accounts.md#projects-in-the-customer-panel), above its page. The next steps use **Sites**, **Apps**, **Files and access** and **Backups**.

## 7. WordPress

1. In **Sites**, choose **Add a site**. WordPress is chosen already.
2. Enter your domain, such as `press.example.com`. Without one, choose **Decide later**.
3. Choose **Put it online**, and see it being made. It takes about a minute. The first time, the server also installs Apache, PHP and MariaDB.

At the end the light in the door comes on. **Write the first page** signs you in to WordPress. Later, that is **Edit in WordPress**, on the project's **Overview** or under **Sites**: there is no password to remember. [Adding a site](adding-a-site.md) has the rest: a shop, files of your own, and domains that you have elsewhere. See [WordPress](wordpress.md) for updates and moving it.

## 8. Laravel

The same way: choose **Laravel**, under **Something else**, and give it the site name `lara` under **More**. You get a new Laravel app with its database, a queue worker and the scheduler. Its code is in `sites/lara` of the project's files. Change it there, over SFTP or [with Git in the terminal](ssh-and-files.md).

## 9. A Node.js app

1. In **Files and access**, choose **Browse files**, make a folder `hello` and open it.
2. Upload your app's files. To try it, a file `server.js` with this is enough:

   ```js
   const http = require("node:http");
   http
     .createServer((req, res) => res.end("Hello from Node.js " + process.version))
     .listen(process.env.PORT, process.env.HOST);
   ```

   An app must listen on the port and the address that it finds in `PORT` and `HOST`.
3. In **Apps**, choose **New process**. Name it `hello`, choose the runtime *Node.js 22*, the folder `hello` and the command `node server.js`. Choose **Create process** and wait until it says **Running**. An app with packages also gets a [build command](processes.md), such as `npm ci`.
4. In **Sites**, make a site `hello` with a domain of its own. Choose *An app* as what it runs, and `hello` as the app.

## 10. An app from a Compose file

1. In **Apps**, under **Container apps**, choose **New container app**, name it and paste its Compose file. This one is a web server with a database:

   ```yaml
   services:
     web:
       image: public.ecr.aws/docker/library/nginx:1.29-alpine
       ports:
         - "8080:80"
       depends_on:
         - db
     db:
       image: public.ecr.aws/docker/library/postgres:17-alpine
       environment:
         POSTGRES_PASSWORD: ${DB_PASSWORD}
       volumes:
         - data:/var/lib/postgresql/data
   volumes:
     data:
   ```

2. The form asks for a value for every `${NAME}` in the file. Enter a password for `DB_PASSWORD`. It is stored encrypted.
3. Choose **Create container app** and wait until both services say **Running**. The first time, the server also installs Podman.
4. In **Sites**, make a site with a domain, choose *An app*, and `web (port 80)` of the container app.

Not every Compose file may run here: [the guide](container-apps.md) says what is refused and why.

## 11. Backups

**Back up every night** is on already. In **Backups**, choose **Back up now** to see that it works. A backup has the files, the databases and the volumes of the containers. **Look inside** shows what is in it, and puts back as much of it as you choose.

If the backups are still in a directory on the server, now is the time for [a better place](backups.md).

## What next

- **Turn [disk limits](disk-limits.md) on**, so that no project can fill the disk. It takes a restart of the server, which is easiest now, while nothing depends on it. It also shows that everything comes back.
- [Alerts](monitoring.md#alerts): what Innkeeper watches, and how it tells you.
- [The firewall](firewall.md) and [Guard](guard.md): what is closed, and who gets banned.
- [Updates](../alpha.md#updates): how to hear of a new release, and how to install it.
- [When the server is lost](recovery.md#when-the-server-is-lost): read it before you need it.
