# Spike: mailboxes with Postfix and Dovecot

Can the two do what Innkeeper needs, with little memory and with as little of their settings as possible that changes? The results are in [ADR-0037](../../docs/adr/0037-mailboxes.md#the-trial).

`run.sh` runs as root on a new Ubuntu 24.04 or AlmaLinux 9 that holds nothing else, never on one with data. It installs both, writes their settings, and tries them for about half a minute.

- `setup.sh` has the settings: two domains of two projects, and a user ID for each project's mail.
- `tables.py` answers Postfix's questions: domains, mailboxes, addresses that forward, the sender of what is forwarded, and whose program is connecting. In Innkeeper that is `ik-mail`.
- `sink.py` is another server's mail server, which writes down what it gets.
- `try.py` sends as a stranger, as a project's program and as a mail program, signs in, fills a mailbox, and measures memory.
