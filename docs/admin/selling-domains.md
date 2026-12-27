# Selling domains

Your customers can have a domain with their hosting, without going to somebody else for it. You sell it as a reseller of a **registrar**: that is who may register domains with the registries ([ADR-0053](../adr/0053-domains.md)). It is for a [commercial hosting service](products-and-prices.md).

> **Being built.** Now you can connect your account with a registrar. Endings with their prices, and ordering a domain, come next.

What you do with domains that you or your customers have already is in [Domains and DNS](domains.md).

## Your account with a registrar

You need an account of your own, with money in it: each domain is paid from that at the moment in which it is registered or renewed. Innkeeper knows two registrars. You can have both.

| | [Openprovider](https://www.openprovider.com/) | [OpenSRS](https://opensrs.com/) |
|---|---|---|
| Good for | Many endings of European countries, `.de` too | North America |
| What you enter here | The name and password of a contact person that you make for Innkeeper alone | Your name as a reseller, and a key |
| What to turn on there | The access under **API**, on the page of that contact person | The address of your server, among those that may call. OpenSRS takes calls from no others |
| For trying out | A place of its own at `cp.sandbox.openprovider.nl`, with another account | A place of its own, *Horizon*, with another key |

**Sales → Domains** connects it. Innkeeper signs in at once, and shows whose account it is and how much money is there. If the registrar does not let it in, the page says what to do. The password or key is kept encrypted, and nobody can read it here again.

**Try it out first**, with an account for that: tick **It is an account for trying out**. Nothing that is registered with it is in the world, and it costs nothing.

Each hour, Innkeeper signs in again and looks how much money is there. If the registrar does not let it in any more, such as after somebody changed the password there, those who do the billing get an email.

**Disconnect** has Innkeeper forget the password or key. Domains that are registered there stay registered. If you connect the same account again later, they go on where they were.

Owners and staff with the role *Billing* can do all of this, and it is in the [audit log](staff-and-roles.md).
