# Programs that work with Innkeeper

Four small programs to copy and change. Each works as it is, and our checks run all of them. They are under the [Apache licence](../LICENSE), so you can put them into programs of your own.

| | What it does | Its key needs |
|---|---|---|
| [`certificate.sh`](certificate.sh) | Proves a domain to a certificate authority with a DNS record, for certbot | *Projects: See*, *DNS: See and change*, for the one project |
| [`new-version.sh`](new-version.sh) | Puts a new version of an app online from a build server, and fails if the build fails | *Projects: See*, *Apps: See and change*, for the one project |
| [`bills.py`](bills.py) | Writes a month's bills and credit notes as a table, for the books | *Bills and payments: See*, of the host |
| [`webhook.py`](webhook.py) | Hears of what happens, checks that it was Innkeeper who called, and asks for the rest | *Bills and payments: See*, of the host |

An owner makes the key on the page **Programs** ([guide](../../docs/admin/programs.md)). Tick no more than the table says.

## Where the key belongs

- In a file that only the program can read, or in the build server's own store for secrets. Not in the repository, and not in the command itself: everybody on that machine sees that in the list of processes.
- The scripts take it from the environment, and hand it to `curl` without showing it.

## What to think of

- **Ask again if no answer comes**, with the same `Idempotency-Key`. `new-version.sh` does that.
- **Wait if there is too much at once.** `429` comes with `Retry-After`, as in `bills.py`.
- **Sums are whole numbers** of the smallest unit. Do not make fractions of them: `bills.py` shows how to write them.
- **Do not mind what you do not know**: new fields and new kinds of events come without notice.
- All that there is to call is on the page **What programs can call**, and at `/api/v1/openapi.json` for tools.
