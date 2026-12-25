# Spike: a fair share for every project

What do the kernel, the databases and the network of a plain Ubuntu 24.04 and AlmaLinux 9 offer, so that one project cannot take the server from the others? The results are in [ADR-0035](../../docs/adr/0035-plans-and-a-fair-share.md#the-trial).

`run.sh db|memory|disk|network` runs on a test server as root, never on one with data. It makes two users with the slices that the agent makes: `ika` takes all it can get, and `ikb` is the neighbour whose times are taken.

- `probe.py` is the neighbour: it does what a page does, again and again, and prints how long that took.
- `noise.py` asks a database long questions, or changes all rows, on many connections.
- `share.py` puts the threads or processes that work on a project's long questions into a control group of the project's own.
- `visitors.py` is many visitors at once on one page. It ran against an installed Innkeeper, on a PHP page that sleeps for 20 seconds, while another site of the same Apache was asked. `run.sh` does not use it.

The four parts ran on 2026-12-25 on GitHub's runners, in virtual machines with 4 processors and 4 GiB, with the systems' own MariaDB 10.11 and PostgreSQL 16. Each takes three to twelve minutes.

What the runs taught about the scripts themselves:

- A service has no share of the processor to divide until it is given one (`CPUWeight=`). That works while it runs.
- `systemctl daemon-reload` takes the division away again without a word. `share.py` does not notice, and the agent must.
- On Ubuntu 24.04, `run.sh network` lets programs make user namespaces, as `pasta` alone may not. Podman has a profile for that.
