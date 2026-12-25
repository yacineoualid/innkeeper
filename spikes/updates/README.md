# Spike: updating Innkeeper, and going back

The first slice of the [P2 plan](../../docs/p2-plan.md) updates Innkeeper from its console. This spike asked what that takes: how long an update is felt, whether one can go back, and what it costs to check a release's signature on every server. The decision is [ADR-0033](../../docs/adr/0033-updates-from-the-console.md).

## Results

On 2026-12-25, in Claude's container, with a systemd of its own for each system.

### An update, and back

`run.sh`, from a build of `main` (database version 33) to one with slices 12 and 13 (version 38), by the installer, and back by hand.

| | Ubuntu 24.04 | AlmaLinux 9.9 |
|---|---|---|
| The installer, over the older version | 9.6 s | 5.0 s |
| Sites away meanwhile | 0.07 s, twice | 0.07 s, once seen; one visitor waited 1 s |
| The panel away meanwhile | 0.25 s and 0.12 s | 0.21 s and 0.11 s |
| The packages of before | 3.1 s | 1.4 s |
| Sites away meanwhile | 0.06 s | 0.07 s |
| The panel, until the database's copy was loaded | by hand | by hand |

- **Sites hardly notice an update.** The edge starts anew twice: the package does it, and then the installer again. Once is enough.
- **Going back works** with the packages of before and the copy of the database that each update makes. Loading that copy took under half a second.
- **It showed a fault, mended since**: the older version ran on the newer database without a word, and copied it at every start. As three copies are kept, the good one was gone after three restarts. The version that one goes back to must know better, so this is in the first release.
- What only the newer version knew, such as disk limits, stays on the server and is no longer managed. The agent says so.

### Checking a signature

`verify/` checks a [Sigstore](https://www.sigstore.dev/) bundle without a network, with the library [sigstore-go](https://github.com/sigstore/sigstore-go) 1.4.2. Its test data has a real one, of a package that a workflow on GitHub signed.

| What | Answer |
|---|---|
| The bundle as it is | right, in 6 ms |
| Another workflow's identity | refused |
| Another file | refused |
| One bit of the signature, of the certificate, or the contents changed | refused |
| Without the entry in the public log, or with another time in it | refused |

| How | Size | Compressed |
|---|---|---|
| In the agent | 18.6 MB grow to 28.0 MB, with 41 more modules in a program that runs as root | 5.1 MB grow to 7.4 MB |
| A program of its own | 18.3 MB | 5.1 MB |
| `cosign` 3.1.6, built from source | 105 MB | |

## Not tried

A server with hundreds of sites, whose edge has more to load; an update of several servers; and a real release's signature, as there is no release yet.
