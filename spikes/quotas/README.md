# Spike: project quotas on a server's own disk

Can a server that already runs get project quotas for its root file system with one restart? Do they hold, can a project get out, and does the server still start with a kernel that cannot do them? The results are in [ADR-0031](../../docs/adr/0031-disk-quotas.md#the-trial).

- `quota.py` makes the kernel's calls that the agent will make: it marks a tree of files, sets a limit, reads the use, and has ext4 enforce the limits.
- `run.sh` is run on the server as root, a phase at a time, with a restart in between: `facts`, `prepare`, `check`, `break`, `broken`, `off` and `gone`. It prints Markdown.

It changes how the server starts. **Never run it on a server that matters.**

On GitHub, the workflow [`spike-quotas.yml`](../../.github/workflows/spike-quotas.yml) runs it on new virtual machines with Ubuntu 24.04 (ext4) and AlmaLinux 9 (XFS), when a pull request changes it or by hand. It takes about five minutes.
