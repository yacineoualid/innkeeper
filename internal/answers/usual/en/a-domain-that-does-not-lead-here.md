# Your domain does not lead here yet
Subject: domains

A domain leads to a server by records that are looked up all over the world. After a change, it takes from some minutes to two days until everybody sees the new ones. So first: did you change something in the last two days? Then wait, and look at the site with another device or over your phone's network.

## Where to look

In the panel, open your site, and there **Address**. **Check DNS** asks where each domain leads, and says to which address it points now, and to which it should.

## Two ways to let it lead here

- **The name servers.** Add the domain in the project's section **Domains**. It shows two name servers. Enter them where you bought the domain, in place of those that are there. From then on, everything about the domain is here in the panel. Before that, compare the list of records with what your old provider has, above all if you get emails with this domain.
- **One record.** If the DNS is to stay where it is, enter there what the page **Address** of your site lists: an `A` record for the domain and for `www`.

## If it still does not work

- Is there a second record of the same kind that leads elsewhere? Take it away.
- Is there an `AAAA` record? Then many visitors go there. Take it away, too, if it leads elsewhere.
- Is the domain signed (DNSSEC) at the old provider? Turn that off there, wait for two days, and change the name servers only then.
- Is Cloudflare in between, with the orange cloud? Then its addresses show, and not ours. That can be right.
