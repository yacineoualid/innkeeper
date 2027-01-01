# Sell in WHMCS what runs here

Your customers order, pay and write tickets in WHMCS, as before. What they buy runs on Innkeeper. A module for WHMCS makes the project for an order, changes its plan, suspends it when a bill is not paid, lets it go on, and ends it. A click in WHMCS opens the panel ([ADR-0065](../adr/0065-behind-whmcs.md)).

So you can move one server here, and leave the shop where it is. If you think of leaving WHMCS as well, [see what would become of it](leaving-whmcs.md).

> **Nobody of the project has seen this module in a WHMCS.** Its licence [does not let us](../p4-plan.md#we-must-not-use-cpanel-or-whmcs-to-build-this). We wrote it from [their documentation for developers](https://developers.whmcs.com/provisioning-modules/), and our checks call it as that says. **Try it in a test copy of your WHMCS first**, with an order of your own, and [tell us](https://github.com/yacineoualid/innkeeper/issues) what is not as it is written here.

## What you need

- Innkeeper with an [address of its own](first-server.md) and a certificate. The module speaks with nothing else.
- A server that customers are let into, so no *personal server* ([Settings](setup-and-settings.md)).
- [Plans](plans.md), with the names that you will write into your products.
- A WHMCS that still gets updates, with PHP 8.2 or later. The module needs PHP's cURL, as WHMCS does.

## Set it up

### 1. A key in Innkeeper

**Programs → Make a program… → Tick what WHMCS needs.** That ticks two areas and nothing else ([what they are](programs.md#a-program-that-sells-what-runs-here)). Enter the address of the server with WHMCS under **Only from these addresses**. Copy the key: nobody can read it again.

### 2. The module in WHMCS

Each [release](https://github.com/yacineoualid/innkeeper/releases) has `innkeeper-whmcs-VERSION.zip`. Its sum is in the signed `SHA256SUMS` ([how to check](../releases.md)). Unpack it in the folder of WHMCS, so that there is `modules/servers/innkeeper/innkeeper.php`.

### 3. A server in WHMCS

Add a server with the module **Innkeeper**:

| | |
|---|---|
| **Hostname** | The address of your panel, such as `panel.example.com`, without `https://` |
| **Access Hash** | The key |
| **Port** | Empty, unless your panel has another one than 443 |

*Test Connection* says whether it works. All your Innkeeper is **one** server in WHMCS, however many machines it has: Innkeeper chooses on which a project goes.

### 4. A product in WHMCS

Choose the module **Innkeeper** and the server, and enter under **Plan** the name of a plan here. A wrong name is refused with the first order, and the answer lists the plans that there are.

## What happens then

| In WHMCS | Here |
|---|---|
| **Create** | A customer for the client, if there is none yet, with the name that WHMCS has. A project with the plan, whose name WHMCS then shows as the user name. An empty PHP site for the domain |
| **Suspend** | The project stands still, and its people read why. It has [a reason of its own](suspending.md), beside yours |
| **Unsuspend** | It goes on, unless you suspended it here for something else. Then WHMCS shows your reason |
| **Terminate** | It is removed, after a last backup if there is a [place for backups](backups.md). You can put it back for 30 days |
| **Change Package** | It gets the other plan. If it has more than that allows, the answer says what |
| **Open the panel** | The client is in the panel here, for a day |
| **The daily job** | WHMCS writes down space and traffic |
| **Server Sync** | WHMCS shows what is here and not there, and the other way round |

Asked twice, each of these happens once. So press the button again if no answer came.

### The domain

A domain that leads elsewhere works once it leads here. **One that led here before somebody ordered it needs a proof**, as with customers in the panel: a TXT record in its DNS. Many domains lead to a server long after their owners left it, and an order is easily typed. WHMCS shows the record beside the service. If you know that the domain is your customer's, say so here, on the site's page.

### The first email

Innkeeper writes nothing to somebody who ordered in WHMCS. WHMCS has its own welcome, and that has to change: there is no password here. For example:

> Your hosting is ready. Open it under **My services**, with the button **Open the panel**.
>
> Your website's address is [the domain]. Please have it lead to [the address of your server].
>
> You need no password. In the panel, you can make a passkey: then you can also go there directly, at [the address of your panel].

## Whom the click lets in

The person of that client, who is the owner of the customer here. Nobody else:

- not somebody of your staff, whatever address stands in WHMCS;
- not a customer who has something here that WHMCS does not sell, such as a project that you made for them, or something from the [shop](shop.md) here.

They come to the page where one signs in with a passkey instead. So does everybody if you did not tick *Letting customers in*.

**A new email address** in WHMCS comes here with the next click or change, as long as the person has no passkey here. After that, they change it here themselves.

## For a reseller

A [reseller](resellers.md) of yours can sell in a WHMCS of their own what runs on your server. All on this page is the same for them, but for three things:

- They make the program in **their** console, under **Programs**. Its key reaches their customers alone.
- **Plan** is the name of one of their own plans. What you let them have is the limit: if it is used up, *Create* fails, and says why.
- Their clients come to the panel at the reseller's address, if they have [a name of their own](resellers.md#a-name-of-their-own).

**Hostname** can be your panel's address or theirs. They need no *They may sell to their customers here* for this: that is for [selling here](resellers-who-sell.md), and this is selling there.

If you [take a customer over](resellers-who-sell.md#take-their-customers-over), the reseller's WHMCS finds nothing of them here any more. It may go on billing for it, so the reseller has to end the service there.

## Accounts that came from cPanel

WHMCS sells them already, and is to go on doing so, with their prices and bills.

1. [Move them](moving-a-server.md), and switch them over.
2. **Programs → More → What it sells → Give it projects…** Choose the old server under **Came from**, and give all of them.
3. In WHMCS, give each service a product with the module Innkeeper, and the new server. Leave its user name and its domain as they are.

With the first thing that WHMCS then asks for a service, Innkeeper finds the project by its user name and domain. Nothing is made anew. If the name was taken here and the project has another one, the old one is found as well.

**Do this before you end anything there.** A *Terminate* in WHMCS while the service still has the old server ends the account over there.

## If something is wrong

| WHMCS says | |
|---|---|
| *does not answer: SSL …* | The certificate is not for the hostname that you entered, or there is none |
| *this key is not good* | It has ended, a letter is missing, or the program was stopped |
| *this key does not work from your address* | WHMCS calls from another address than you entered under **Only from these addresses** |
| *this program may not do that* | **Change…** it here, and **Tick what WHMCS needs** is what it should have: *Sold in another program: All* |
| *there is no project for this service* | It was removed here, or was here before and you did not give it to the program |
| *It stays suspended in Innkeeper for another reason* | You or your staff suspended it here. Let it go on here |
| *has more than the plan … allows* | The customer has to remove something first, or gets a larger plan |

The log of modules in WHMCS has each call, with what came back. The key and the links are not in it. The [audit log](staff-and-roles.md) here has all that the program did.

## What it does not do

- **Prices, bills, tickets and domains** stay in WHMCS. Innkeeper does not look at them.
- **Extras**, such as more space for some euros, are not passed on. Make a plan and a product of each.
- **Passwords**: there is none here, so there is nothing to change.
- **What we do not know**: their documentation does not say in which units WHMCS counts space and traffic. The module writes megabytes. Nor does it name the reason of a suspension. If WHMCS passes it on, the client reads it here. Otherwise they read that their host suspended it.

## Change what the client sees

`modules/servers/innkeeper/clientarea.tpl` is what stands beside the service. It is under the Apache licence, as the whole module is, so change what you like. An update of the module replaces it, so keep a copy.

## Another program than WHMCS

The module only calls seven addresses, which every program can. With a key in `$KEY` and the program's own number for what it sold:

```bash
curl -X PUT https://panel.example.com/api/v1/elsewhere/services/4711 \
  -H "Authorization: Bearer $KEY" -H 'Content-Type: application/json' \
  -d '{"plan": "Small", "domain": "example.com",
       "client": {"number": "12", "name": "John Smith", "email": "john@example.com"}}'
```

`GET` on the same address returns it, and `POST` to `/suspend`, `/resume`, `/end` and `/let-in` below it do the rest. `GET /api/v1/elsewhere/services` returns all. The page **Programs → What programs can call** has each of them with an example, under *Sold in another program* and *Letting customers in*.

What is done against somebody who gets the key is in the [threat note](../security/threat-note-programs.md#what-somebody-sells-in-another-program).
