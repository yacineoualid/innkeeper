# 0064. The switch

- **Status**: Proposed (accepted with its merge). The questions are decided as recommended, as the owner said for all of P4 on 2026-12-28
- **Date**: 2026-12-29

## Context

The sixth slice of the [P4 plan](../p4-plan.md#6-the-switch-l). Accounts of a running cPanel server come here, and are kept up to date each night ([ADR-0063](0063-from-a-running-server.md)). Their sites here are closed. The old server still serves everybody.

Now comes the evening that hosts fear. Three hundred sites change their address. A shop takes an order on the old server while its database is on its way. A mail arrives where nobody looks any more. A customer has the DNS at another company, and is on holiday. The next morning, twenty people call.

After this slice, one click switches an account over: what differs is known before, visitors wait for a minute or two, no order is lost, and nobody has to be there. If something is wrong, one click goes back.

### What there is

- A move is *here* until somebody clicks *Go live*. Then its sites open, its jobs run, and nothing is fetched any more but mail.
- Innkeeper reaches the old server as root over SSH, with a short list of commands. Until now, it has only read there.
- Certificates came along, as far as they were valid. The DKIM key and the passwords, too.
- [D5](../p4-plan.md#decisions): Innkeeper may read there at any time. For the switch, and only after a click, it may change DNS records there and lead visitors on.

### What cPanel offers

From its public documentation; [nobody of the project has it](../p4-plan.md#we-must-not-use-cpanel-or-whmcs-to-build-this).

- [`set_service_proxy_backends`](https://api.docs.cpanel.net/openapi/whm/operation/set_service_proxy_backends/) has the old server pass an account's requests on to another one, and [`unset_all_service_proxy_backends`](https://api.docs.cpanel.net/openapi/whm/operation/unset_all_service_proxy_backends/) ends it. cPanel's own [Live Transfer](https://docs.cpanel.net/whm/transfers/transfer-tool/) "redirect[s] web and mail traffic to the destination server".
- [`set_manual_mx_redirects`](https://api.docs.cpanel.net/openapi/whm/operation/set_manual_mx_redirects/) has Exim send a domain's mail to a server that is named, whatever the `MX` record says.
- [`parse_dns_zone`](https://api.docs.cpanel.net/openapi/whm/operation/parse_dns_zone/) and [`mass_edit_dns_zone`](https://api.docs.cpanel.net/openapi/whm/operation/mass_edit_dns_zone/) read and change a zone. An edit names the zone's serial number, and fails if somebody else changed it meanwhile. What a parsed zone looks like is not in the documentation. The open-source program [lego](https://github.com/go-acme/lego/tree/master/providers/dns/cpanel) reads it, and we read the same fields.
- [Files of one's own](https://docs.cpanel.net/ea4/apache/modify-apache-virtual-hosts-with-include-files/) for the web server of one account.

### Trial (2026-12-29)

Apache 2.4.58 as the old server with such a file, a small TLS server as the new one, and Exim 4.97 with a list as cPanel's documentation describes it.

| Tried | Result |
|---|---|
| All visitors get a page *One moment*, by a rule with an end: `RewriteCond %{TIME} <20261229045357` | It holds 63 ms after the reload |
| An order that was under way for a second when that began, and took four | It went through, and was written |
| Nobody ends it | At the time in the rule, the site is there again |
| Visitors are led on with `ProxyPass` | After 113 ms, the new server answers. It sees the site's name, in TLS as well, and the visitor's address in `X-Forwarded-For` |
| A visitor sends an `X-Forwarded-For` of their own | Apache adds the true one at the end: `8.8.8.8, 127.0.0.1` |
| An address with `%2F` in it | "Not found", until `AllowEncodedSlashes NoDecode` and `nocanon` were there |
| `exim -bt anna@shop.example`, which sends nothing | It says where a mail would go: `router = manualmx`, and the address of the new server |

## Decision

### Before: what is different

1. **Compare** fetches the first page of each site and up to ten pages that it links to, from the old server and from the new one, with the same name. It compares the answer, the title, the text, pictures and styles that are missing, and messages of PHP such as *Fatal error*.
2. **Each site gets one word**: *the same*, *different*, or *worse here*. Behind it stand both sides next to each other, with two links to look oneself. News and prices change, so *different* is for a person to look at, and holds nothing up. *Worse here* does, until somebody says that it is all right.
3. **Mailboxes are compared by their messages**: how many there are over there, and how many here. The tables of databases are counted with each fetch already.
4. **It only reads**, as a visitor does: no forms, and no links that sign out, delete or buy. Addresses are fixed: whatever a page links to, only these two servers are asked. After each fetch, it can be done again, for one account or for many.
5. It works for accounts from archives, too, with the address that is in the archive.

### Getting ready

6. **Where the DNS of each domain is** decides what happens:

   | The zone is | At the switch |
   |---|---|
   | on the old server | Innkeeper changes the records there |
   | here | It has the right records already |
   | elsewhere | The customer gets a letter with what to enter, and may take their time (decision 14) |

7. **Get ready**, a day before: Innkeeper sets the records that will change to five minutes, on the old server. The page says from when on everybody has noticed. This is no must, as the old server leads everybody on.
8. **The page says what is in the way**: a name without a certificate, a site that is worse here, changes that could not come, an account that was not fetched for days.

### The switch

9. **Switch over** is for one account or for many, now or at a time, such as 02:00. As many go at once as accounts are fetched at once. *(Changed with the [exit check of P4](0072-the-exit-check-of-p4-and-v0.4.md): they went one after the other, and two hundred took two hours.)* A list says before what will be changed on the old server.
10. **What happens for each account:**
    1. All that has changed is fetched once more. Visitors notice nothing.
    2. **The pause.** The old site shows *One moment*, and its jobs stop. Innkeeper waits for the requests that are under way, and makes the last copy: databases, files, mail.
    3. Innkeeper looks whether the sites here answer, with what was copied last. Then the project opens.
    4. **The old server leads on**: visitors and mail both. Innkeeper checks it: it asks the old server for a page that only the new one can answer, and Exim for where a mail would go.
    5. The records are changed.
    6. Mail that came to the old server in these minutes is fetched.
11. **The pause is as long as the last copy**, usually a minute or two. The page says how long the one before took, and afterwards how long it was.
12. **The pause ends by itself.** It is a rule with a time in it, which Innkeeper moves on while it works. If the new server vanishes in the middle, the old site is back after ten minutes, as if nothing had been. If Innkeeper finds that the pause had ended before the copy was done, it does not open the site here.
13. **If anything fails before the site here is open, the old one goes on**, with its jobs, and the page says why. After three such accounts in a row, the rest wait for a person. **Once the site here is open, there is one truth**: if leading on fails, the old site keeps showing *One moment*, and never takes an order again, until somebody tries again or goes back.
14. **The old server goes on leading** for as long as it stands. So nothing depends on how fast somebody changes their DNS. The page says for each site when the last visitor came that way, and for each domain whether it leads here. That tells when the old server can be switched off.

    *(Added with the [exit check of P4](0072-the-exit-check-of-p4-and-v0.4.md), as it brought two hundred accounts, and some of them were suspended. Before, these could not be switched over, and a customer who paid afterwards would have had a site on neither server.)* **A suspended account is switched over like the others.** cPanel closes its sites itself, so there is no pause to make and none to look at, and nobody waits for sites here to answer. Our rules are written over there all the same: cPanel shows its own page first, but if somebody lets the account go on there, the old site must not come back.

### How the old server leads on

15. **By cPanel's own way first**, as it knows all about its web server, its mail programs and whatever stands before them. If that is not there, or the check fails, by a file of ours for Apache. If that fails, too, it is said. Visits without encryption come here without it, too, and are not sent to HTTPS: over there, a name may have no certificate. It can get one here that way, before its DNS changes. *(Added with the exit check of P4:)* a name that has no certificate here yet does not keep the account's others closed. Whoever asks for it with encryption sees an error of the old server until the certificate comes, and the page of the switch names it.
16. **Its jobs stay stopped.** Two servers that both send a newsletter or charge a card would be worse than none. Each line of the crontab gets `#innkeeper#` before it, so anybody over there sees what happened, and can undo it by hand.
17. **Nothing is deleted over there**, and the account is not suspended.

### Visitors and mail that come by way of the old server

18. **Their own address counts**, and not the old server's: in logs, rules of a site, and limits for sign-ins. The edge takes it from the last entry that the old server wrote, only from that server's address, and only for sites that were switched over from there. Otherwise, all of them would look like one visitor, and be shut out together.
19. **The old server is never banned**, and nobody is banned for what came by way of it, as whoever has an account over there could write any address.
20. **Mail is judged by who brought it to the old server.** What is clearly spam goes into Junk, and is not refused: the old server would send it back to somebody who never wrote it.

### Records

21. **Only those that lead to the old server change**: addresses to ours, an `MX` record with the old server's name to our mail server's, and the SPF record gets our address besides. What changes is remembered for five minutes from then on, also without *Get ready*: if somebody goes back, visitors notice that soon, too. Those for cPanel's own pages stay. What was there before is kept, for the way back.
22. **The letter** has the same list, as a table of what is and what it shall be, for whoever has the DNS elsewhere. The staff sees it before it goes out, and can copy it if the project has no customer. A second one follows after a week, if nothing happened.
23. **Name servers.** Zones on the old server end with it. The page counts how many domains still use them. Whoever has names of their own, such as `ns1.host.example`, gives those names the new server's address when all zones are here, and all domains follow at once. For the others, the letter names our name servers, but only for a domain whose zone is here: with an empty name server, the domain would be gone. For one without, it asks the customer to write to the host.

### Back again

24. **One click, for as long as the old account is there.** The records, the crontab and the old site come back as they were, and the project here closes.
25. **It says before what was written here since**: messages, files, databases. That stays here. Innkeeper does not carry it back, and says so: an order that was taken here has to be entered over there by hand.
26. **After that, nothing is fetched by itself**, as it would overwrite just that. Somebody clicks *Fetch what has changed*, and is asked.

### Without the old server's help

27. **Go live** stays, for archives, and for hosts who do the rest themselves. Beside it are the records to enter, and whether they lead here.

### Safety

28. The list of commands in the [guide](../admin/moving-a-server.md) gets longer, and says which ones change something. None of them runs without a click on *Get ready*, *Switch over* or *Back again*. Each is in the journal here, and each switch in the audit log.
29. What we write into files over there is made of an address, a time and an account's name that was checked, and of nothing that anybody typed.
30. Owners and administrators may do this, with a passkey just before. No program can.

## Questions

| # | Question | Options | Decided as recommended |
|---|---|---|---|
| Q1 | **What does the old site do during the last copy?** | (a) A page *One moment*, for a minute or two. (b) It goes on. (c) The account is suspended. | **(a)**. With (b), an order is lost in the one shop where it matters. With (c), visitors read *Account suspended*, and cPanel changes the passwords that we are just copying. |
| Q2 | **What leads people here?** | (a) The old server passes them on at once, and the DNS follows. (b) The DNS alone. | **(a)**. With (b), some stay on the old site for a day, and write there. Whoever has the DNS elsewhere stays until they do something. |
| Q3 | **What becomes of what was written here, if somebody goes back?** | (a) It stays here, and is counted before. (b) Innkeeper carries it back. | **(a)**. Going back is for the first hour. (b) would write into the old server's databases, which is the one thing that must stay as it was. |
| Q4 | **May something be switched over at night by itself?** | (a) Yes, at a time that somebody chose. (b) Only by a click. | **(a)**. It is when hosts do it, and they would rather sleep. What fails goes back by itself or stands still safely, and they get an email. |
| Q5 | **Does Innkeeper try a sign-in to a mailbox?** | (a) It compares the messages. A person can try with a password in the webmail. (b) It asks customers for a password. | **(a)**. Nobody knows these passwords, and nobody should ask for them. What came along is the same hash, so what worked there works here. |

## In pull requests

1. This design.
2. Comparing.
3. On the old server: records, the pause, leading on, and all of it back.
4. Here: visitors and mail that come by way of it.
5. The switch in the control plane: steps, many at once, at a time, back again.
6. The pages, and the letter.
7. The threat note, the guide, and the checks on both systems.

## Consequences

- Our key to the old server is now one that changes things there. The threat note says what that means.
- The old server has to stand for some weeks after the last switch. The page says when it is no longer needed.
- Nobody of us can try cPanel's own way of leading on. Therefore each switch checks it for itself, and has a second way.

## Alternatives considered

- **Suspending the account over there**, as cPanel's own transfer does at the end. It would stop everything at once, but it changes the account, and visitors see it if something fails.
- **A tunnel or a proxy of ours on the old server.** One more program over there, on systems that we do not support.
- **Replicating the databases**, so that there is no pause. It needs settings of the old database server, a restart of it, and the same versions.
- **Pictures of pages, compared by pixels.** They need a whole browser on the server, and differ with each advertisement.
