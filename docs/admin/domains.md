# Domains and DNS

DNS says where a domain's sites, mail and everything else are. It can be in one of two places:

- **At another provider**, such as the one where you bought the domain. Add there what a site's page [shows](hosting-accounts.md#projects-in-the-customer-panel). You need nothing on this page.
- **Here.** Then Innkeeper's name server answers for the domain, and you change its records in the panel.

## The page

**Domains**, in a project, has every domain that its sites, its mail or its people have to do with, in one list: those whose DNS is here, those that [were registered here](selling-domains.md#what-your-customers-do-with-their-domains), and those that a site has and that are elsewhere altogether. Each says whether it leads here, until when it is somebody's, and what uses it. If a site waits for one that does not lead here yet, that stands on top.

**The page of a domain has all about it:**

| | |
|---|---|
| **What is under it** | Each name, and where it leads, *in words*: *Shop*, *Your mailboxes here*, *Another server, 203.0.113.80*. **As records** shows the same as other providers do, with types and values. One can change it in both |
| **Yours until …** | For one that was registered here: what a year costs, whose it is, where it leads, and how it moves away. Only the customer's owners see that |
| **Safe on the way** | [DNSSEC](#dnssec-signed-domains), the certificates of its names, and when we last asked the registry |
| **Changed lately** | Who changed which record when, with the way back |
| **Its mail** | Leads to [the page about that](mail.md#the-page) |

Of a domain that is registered with somebody else, the page says only that: nobody tells us until when. If you sell domains, your customer can move it here from there.

## Before the first domain: the name servers

An administrator does this once.

1. Choose two names below a domain of yours, such as `ns1.host.example` and `ns2.host.example`.
2. Where that domain's DNS is, add an `A` record for each, with the server's address. If the domain itself is to have its DNS here, enter them at its registrar as well, with the address. Registrars call that *glue*, *host* or *child name servers*.
3. In **Settings → Server identity**, choose *This server* for DNS, and enter both names.

The server needs the role *DNS*. The first server has all roles unless you chose others at setup. With the first domain, Innkeeper installs [PowerDNS](https://www.powerdns.com/powerdns-authoritative-server) and opens port 53 in the [firewall](firewall.md). If your hoster has a firewall of its own, open port 53 there too, for TCP and UDP. If `ufw` or `firewalld` runs on the server, Innkeeper [leaves it alone](firewall.md): open the port with `sudo ufw allow 53`, or with `sudo firewall-cmd --permanent --add-port=53/tcp --add-port=53/udp` and `sudo firewall-cmd --reload`.

Both names can lead to one server. That is enough for most endings. Some registries want two different addresses, such as that of `.de`; the panel says so. When the only name server is down, nobody finds your domains, not even for mail that another provider takes. [A second one](#a-second-name-server) helps with both.

**Settings → Name servers** shows whether both names lead where they should, and what to enter if they do not.

## Move a domain here

**First here, then at the registrar.** The other way round, nobody finds the domain in between, and only an administrator can add it.

1. In the project, open **Domains** and choose **Add a domain**, or type *add domain* into [Find or do](find-or-do.md). Enter the domain. Meanwhile Innkeeper asks its present name servers for the records at over 150 names that people usually have.
2. Choose **Yes: lead it here**. The domain is here then, with the records that were found. Nothing changes for anybody yet.
3. **Look through its records.** Nobody can ask DNS for all of them, so **compare them with the list at your present provider**. Add what is missing, or, if you can download a zone file there, **Take over a zone file**. Remove what you do not need.
4. At the registrar, which is where you bought the domain, enter the two name servers that the panel shows, in place of those that are there.
5. Wait. The registry often takes minutes, and the rest of the internet up to two days. Leave the records at the old provider until then: both give the same answers.

The list and the domain's page say how far it is:

| | |
|---|---|
| **Leads elsewhere** | The registry has other name servers |
| **Leads here** | The name servers are yours |
| **Leads here in part** | Some of its name servers are others. Take them away at the registrar |
| **Leads elsewhere again** | It led here, and does not any more |

Innkeeper asks the registry every hour, and in the first two days every ten minutes. **Look again** asks at once.

### Two traps

- **DNSSEC.** If the domain is signed at its present provider, turn that off there first, and wait for two days. Otherwise large parts of the internet refuse the domain once it leads here. The panel warns you.
- **Cloudflare.** For names with the orange cloud, Cloudflare gives its own addresses in place of your server's. They do not work from elsewhere. Enter the real ones.

### A new one, or one that moves here altogether

The same field finds a domain that nobody has, if [you sell domains](selling-domains.md) and whoever types may order. It says what a year costs, and which other endings are free. **Take it** leads to the order, where all that it costs stands, and only the button there orders it.

For a domain that they have with somebody else, there is also **Yes: move it here altogether**: then it is renewed and paid here.

## Records

Choose **Add a line**, a type, and fill in the form. To change one, choose **Change** beside it, in words or as a record. There you can also take it away. A name is relative to the domain: `shop` is `shop.example.com`. Leave it empty for the domain itself, and use `*` for all names that have no record of their own.

| Type | For |
|---|---|
| `A`, `AAAA` | The address of a name |
| `CNAME` | Another name for a name. It cannot be at the domain itself, and has no other records beside it |
| `MX` | Which server takes the domain's mail |
| `TXT` | Texts, such as SPF, DKIM, or proof for a service. Enter them without quotation marks |
| `SRV`, `CAA`, `NS`, `TLSA`, `SSHFP`, `HTTPS`, `SVCB` | Services, certificates, parts of the domain with other name servers, keys |

Changes are collected at the bottom of the list, and nothing happens before you choose **Save**. Whoever goes to another page before that is asked first. If a record is not right, the panel says what is wrong with it. **Remembered for** is the TTL, for which others keep a record. Before a planned change, set it to a few minutes, and wait for as long as it was before.

**Mail at Google or Microsoft…** has the records for mail elsewhere, and shows what it adds and takes away:

- Mail at Google Workspace,
- Mail at Microsoft 365,
- This domain sends no mail: it tells everybody that mail in its name is forged. Use it for each domain without mail.

**Changed lately** names what was changed in the last three versions, and leads to all of them, up to 100, with who saved each. **Compare** shows the difference, and **Bring back** makes an old one the newest.

**Download as a zone file** gives you all records in a form that other providers read.

### Records of sites

A site whose domain is in one of these domains needs no records: Innkeeper adds them by itself, and shows them with yours. They come and go with the site's domains, and follow the server's address. This works for sites of all your projects, and for those of all customers in a domain that is in a project of the host's own.

If the domain already has an `A`, `AAAA` or `CNAME` record for the name, that one stays, such as one from the old provider while you still move the site. The domain's page then says that the name leads elsewhere. **Lead it here** takes the old record away, once you save.

## The same change in many domains

**Domains** in the console lists all domains whose DNS is here, of all projects. Your customers find theirs under *Domains → Change it in several at once*, and a reseller has one with the domains of their customers.

1. Find them: by name, project or customer, or by the address to which they lead. Tick those that you mean, or all that are shown.
2. Say what changes:

   | What | What it does |
   |---|---|
   | **Another address** | Puts a new address in the place of an old one, wherever it stands: in `A` and `AAAA` records, and in the text that says who may send mail for the domain (SPF). A network such as `ip4:192.0.2.0/24` stays as it is. For a server that moves |
   | **Set a record** | The record is the only one of its name and type from then on |
   | **Add a record** | It comes beside those that are there |
   | **Take a record out** | All of a name and type, or the one of them that says something |

3. **See what changes.** The page shows for each domain which records go and which come, and in which nothing changes. If the change does not fit somewhere, such as beside a `CNAME`, it says so. Nothing is saved yet.
4. **Change** them. Each domain gets a version of its own, with your name in its history.

**Take it back** brings all of them back to what they were, as long as you are on the page. After that, each has the version before under **Changed lately**. A domain that somebody has changed since then stays as it is, and the page says so.

Keep the page open until it is done: it goes from domain to domain. If you leave it, those that it did not reach are as before.

Records that Innkeeper adds for sites need none of that. They follow the server's address by themselves.

## All names below a domain

A site can answer on `*.example.com`, so on every name below `example.com` that no other site has. Some apps and networks of WordPress sites want that.

1. The DNS of `example.com` must be here, and the domain must lead here.
2. The site needs a single domain first, such as `example.com`. Then add `*.example.com` to it, as any other.
3. Its certificate comes a minute or two later. The certificate authority wants to see a record in the domain's DNS for that. Innkeeper adds it, and takes it away again.

One such name has one level: `*.example.com` has `shop.example.com`, but not `www.shop.example.com`. A site with a name of its own always comes first. Pages of names below a domain are not kept in the [page cache](page-cache.md).

If the domain has `CAA` records, `issuewild` or `issue` must allow `letsencrypt.org`.

## DNSSEC: signed domains

With signatures, nobody can lead visitors or mail to a false address on their way here. Many of the internet's resolvers check them, and take no other answer. Turn it on once the domain leads here:

1. On the domain's page, under **Safe on the way**, choose **Turn it on…**, and then **Turn DNSSEC on**. Innkeeper makes a key and signs the domain. Nothing changes for anybody yet.
2. Enter what the page shows at the registrar, under *DNSSEC*. Most ask for the key tag, algorithm, digest type and digest. Some ask for the key itself: that is under **The registrar asks for something else**. A few registries, such as those of `.ch` and `.cz`, find the key by themselves within some days.
3. **Nobody can lead it elsewhere on the way** stands there once the registry has it. **Look again** asks at once.

**The registry comes first and last.** If it says that a domain is signed, and it is not, or with another key, large parts of the internet do not find it at all. So:

- **To turn it off**, choose **More**, and then **Turn DNSSEC off**. If the registry knows the key, everything goes on as it is until you have the DS record removed at the registrar. Two days after it is gone, Innkeeper takes the signatures away by itself. Until then, **Keep DNSSEC on** takes it back.
- **To leave for another provider**, turn it off first, and wait until the page says **It is not signed**. While the registry knows the key, Innkeeper does not remove the domain.
- If the registry's key does not fit, the page says so at the top, and there is an [email](monitoring.md#alerts) to the project's customer and to you.

Anybody can make a list of all names in a signed domain. Do not give a secret away in a name.

## A second name server

### Of your own

A small server is enough: it needs little memory, and holds no projects. It should be at another hoster, or at least in another place.

1. In the console, open **Servers** and create a join token with the role *DNS* alone. Install the server with it: see [Add a secondary server](installation.md#add-a-secondary-server).
2. It gets all domains by itself, with their keys, and the second name becomes its. **Settings → Name servers** shows its address. If it is behind a router, choose **Change its address** and enter the one that it has from outside.
3. Enter that address for the second name, where the DNS of its domain is, or at the registrar as *glue*. The page says **Leads there** once that is done.

Names go to servers in their order: the first to the main server, the second to the server that joined first. If the second server goes, its name goes back to the main one, and all domains with it. Then change the address of the name as well.

### Elsewhere

A name server that is not yours can copy all domains and answer for them. There are providers for that, also free ones. In **Settings → Name servers**, choose **Add one elsewhere**, and enter its name and the addresses that hear of changes, as the provider gives them. Innkeeper makes a key, and shows what to enter there.

- Each domain has to be entered at the provider by hand, as a *secondary* or *slave* zone.
- Its name is then in all domains here. Enter it at their registrars as well, beside the two others.
- With the key, one can read the records of all domains, but change nothing. **Show the key** shows it again.
- Before you remove it, take its name away from the domains at their registrars.

A change is there within seconds: Innkeeper sends a notice, signed with the same key. Signed domains are copied with their signatures, and the copy gets new ones each week.

If you run it yourself, this is a zone for [NSD](https://nsd.docs.nlnetlabs.nl/), and others have the same:

```
key:
  name: "innkeeper-…"
  algorithm: hmac-sha256
  secret: "…"
zone:
  name: "example.com"
  zonefile: "example.com.zone"
  allow-notify: 192.0.2.10 innkeeper-…
  request-xfr: AXFR 192.0.2.10 innkeeper-…
```

## Who may have which domain

- Whoever has a domain here has all names below it. A customer cannot add `shop.example.com` if `example.com` is somebody else's, and cannot add the domain of somebody else's site.
- A customer cannot add a domain that leads here already, unless it was theirs here in the last 30 days. Otherwise anybody could take a domain whose owner told the registrar first, and get its mail. An administrator can add it, and should ask who it belongs to. For a site or for mail alone, a [record](customers.md#whose-domain-it-is) shows it.
- Domains count towards the [plan's](plans.md) number of domains.

## Remove a domain

Let it lead to another provider first, with all records there, and wait for two days. If it is [signed](#dnssec-signed-domains), turn that off before. Then choose **Remove…** at the bottom of its page. That takes its DNS away from here. One that was registered here stays the customer's all the same: that ends under **What you have**. If a project is removed, its domains go with it, and come back with it.

**Removed by mistake?** For 30 days, the domain is listed under **Domains** as removed. **Put back** adds it again with the records that it had. If it was signed, turn DNSSEC on again: it gets a new key.

## If something is wrong

| What you see | What to do |
|---|---|
| "There are no name servers yet" | See [above](#before-the-first-domain-the-name-servers) |
| "another program on this server answers DNS questions" | Another name server or a DNS cache, such as BIND or dnsmasq, has port 53. Stop it, or take the role *DNS* from the server |
| "the registry did not say where … leads" | The server could not ask. Check that it can send DNS questions out: `dig com NS` |
| "Large parts of the internet do not find …" | The registry has another key than the domain is signed with. Enter the one that the page shows at the registrar, or have the DS record removed |
| "address not known" at a server in **Settings → Name servers** | It has no address of its own that others can reach. Enter it with **Change its address** |
| **Applying** does not go away beside a domain | The server is offline, or PowerDNS does not run: `systemctl status pdns` and `journalctl -u pdns` on the server |
| A domain **leads here**, and nobody outside gets an answer | Port 53 is closed on the way. The card *Firewall* on the server's page names the ports that are closed there. Look at your hoster's firewall, too |
| Some people see the old site | They remember the old records, for as long as these say |

On the server, `dig @127.0.0.1 example.com` shows what the name server answers. Do not change PowerDNS's settings or zones there: Innkeeper writes both again.

## Limits

The name server answers 100 questions a second over UDP for each network, after the first 500, and all over TCP. This keeps others from using it to flood somebody. A zone has up to 1,000 records.
