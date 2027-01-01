# Your first customer

From a new server to a customer who has a website and mail on their own domain. It takes about half an hour of yours, and up to two days of waiting for the DNS.

You need a server on which Innkeeper is [installed with an address for the panel](first-server.md), and a domain of your own for the names below. Here it is `host.example`, and the server's address is `192.0.2.10`.

## 1. Let customers in

In the setup, choose **The sites of my clients**. If the setup is over already, choose **Settings → What it is for → Let customers in…** ([more](setup-and-settings.md#let-customers-in)).

## 2. Give the server its names

At the provider that has the DNS of your own domain, add:

| Name | Type | Value | For |
|---|---|---|---|
| `host1.host.example` | A | `192.0.2.10` | The server. Mail programs connect to this name |
| `ns1.host.example` | A | `192.0.2.10` | The first name server |
| `ns2.host.example` | A | `192.0.2.10` | The second one, for now on the same server. Some registries want [another address](domains.md#a-second-name-server) |

Then enter the host name in **Settings → This server's addresses**. In **Settings → Name servers**, choose **This installation** for the DNS, and enter both names. Innkeeper says there whether it finds them.

At your hoster, set the **reverse DNS** of `192.0.2.10` to `host1.host.example`, and ask whether **port 25** is open for outgoing mail. Many hosters open it only when asked. Until both are done, much of the mail from your server is refused ([more](mail.md#before-the-first-domain-the-server)).

## 3. Choose a place for backups

**Settings → Backups → Where they go**. Take [a bucket at another provider](backups.md#where-backups-go): a directory on the server is lost with the server. Then download the [recovery kit](recovery.md), and keep it somewhere else.

## 4. Make your plans

A [plan](plans.md) says what a project may have. **Plans → Start with Small, Medium, Large** gives you three to change as you like. *Small* is for one site, such as a WordPress, with ten mailboxes.

## 5. Add the customer

1. **Customers → New customer**: enter the name, and the email address of the owner. Choose **Add customer**.
2. They get a link, by email if you have entered a relay in **Settings → What this server sends**. Otherwise the window shows it once, for you to send.
3. On the customer's page, under **Places for projects**, enter how many projects of each plan they may have, such as one *Small*.

That is your part. [More on customers](customers.md).

## 6. What the customer does

They open the link, make a passkey, and are in their panel. You can send them this list:

1. **Make a project**: a name, such as `bakery`, and the plan.
2. **Bring the domain here**, in the section **Domains**. **Add a domain** finds what the domain has now, and takes it along. So nothing is lost when it moves: only compare it with the list at the old provider. Only then, at the registrar, enter the two name servers that the page shows. The page says when the domain leads here, which takes an hour to two days ([more](domains.md#move-a-domain-here)).
3. **Make the website**: **Add a site**, on the first page, with the domain. [It takes two questions](adding-a-site.md), and about a minute. If the domain still leads to the old website, the site's page says so, with the way **To its records**, where one click leads it here. Do so once the new site is ready.
4. **Make the mailboxes**, in **Email**: **Add a mailbox** for everyone. Each gets a password to give away, with one button that copies all that a person needs. The mail still goes to the old provider. **Let the mail come here…** changes that, in one step ([more](mail.md#move-a-domains-mail-here)).
5. Mail programs ask only for the address and the password. For the browser, there is **Read it**, beside each mailbox.

## 7. Afterwards

- **Look at what they see**: choose **See what they see** on their page. You can change nothing meanwhile, and they can see that you looked.
- **[Alerts](monitoring.md#alerts)** tell you when something is wrong with the server, and the customer when it is their site.
- **[Advice](advice.md)** lists what could be better, for the server and for each project.
- **Before a second customer comes**, write a message from the new mailbox to an address of yours at a big provider, and look where it arrives. [If it is in the spam folder](mail.md#the-good-name-of-a-domain-and-of-the-server).

## If something is wrong

| What | What to do |
|---|---|
| The name servers are "Not found" | The records of step 2 are missing, or not known everywhere yet. Wait for an hour |
| The registrar does not take the name servers | It wants two different addresses. Add [a second name server](domains.md#a-second-name-server) |
| "… which somebody else has here" | Another project has the domain, or one above it. Look whose it is, and [add it for them](customers.md#domains-beside-those-of-others) if that is right |
| They can make no project | All their places are taken, or they have none yet. Enter more on their page, under **Places for projects** |
| Mail does not go out | **Email → Where is a message?** says why ([more](mail.md#where-is-a-message)) |
