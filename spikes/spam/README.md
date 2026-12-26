# Spike: looking for spam with Rspamd

How much memory does Rspamd need, how fast is it, and how much does it learn from people? The results are in [ADR-0038](../../docs/adr/0038-spam-and-trust.md#the-trial).

- `setup.sh` installs Rspamd from its makers on a new Ubuntu 24.04 or AlmaLinux 9, with one process that does all the work and a Redis of its own. Never run it on a server with data.
- `try.py` measures its memory and its speed, teaches it, and asks it about messages that it never saw. It needs a folder with good messages and one with spam, such as [SpamAssassin's public corpus](https://spamassassin.apache.org/old/publiccorpus/) (`20030228_easy_ham` and `20050311_spam_2`).
