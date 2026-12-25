# Threat note: updates from the console

This note covers how a server installs a newer Innkeeper when somebody clicks a button: the control plane's daily look for releases (`internal/updates`), and `ik-update` (`internal/updater`), which runs as root on each server ([ADR-0033](../adr/0033-updates-from-the-console.md)). How releases are made and signed is in the [releases threat note](threat-note-releases.md).

It is listed for the external security audit.

## Assets

- **Root on every server**: whatever an update installs runs as root.
- **The database**, which goes back with a failed update.
- **That security fixes arrive**: an attacker gains by updates that nobody hears of, or that never work.

## Who might attack

- **Whoever took over the control plane**, or a member of staff. They must not become root on the servers by it.
- **Whoever sits between a server and GitHub**, or controls the mirror or the release's files.
- **A project's user** on a server.

## Threats and mitigations

| Threat | Mitigation | Test |
|---|---|---|
| The control plane, taken over, has servers install something of the attacker's | The agent hands `ik-update` nothing but a version number. The place of the releases and the keys are built in, or in `/etc/innkeeper/update.json`, which must be root's. `ik-update` loads the release itself | `TestUpdates`, `TestBegin`, `TestReadConfig`; `updates.sh refuses` |
| Somebody signs their own files, or files are changed on the way | `SHA256SUMS` must be signed by this repository's release workflow, for exactly that version. The certificate, its receipt from the public log of certificates, the entry in the public log of signatures and its place in it are all checked. Every file must have the checksum listed there. There is no switch to go on without | `TestCheck`, `TestCheckWantsEveryProof`, `TestFetchRefuses`; the exit check installs a forged release |
| An older release with a known hole is installed, as it is signed too | Only a version newer than what runs is taken. The signature names the version, so that an old release cannot pose as a new one | `TestBegin`, `TestCheck`; `updates.sh refuses` |
| Someone who may not has servers updated | It needs the permission to manage servers, and a passkey used in the last ten minutes. The audit log has who started it, and how it ended | `TestInstallOnAll`, `TestInstallRefuses` |
| The files are swapped between the check and the installation | They are in a folder that only root can enter. The installer checks them once more | `TestFetch`; `StateDirectoryMode` of the service |
| A release breaks the server | The version before and a copy of the database are at hand before anything is changed, and are put back if Innkeeper or a site does not run afterwards. The other servers wait until the main one is well | `TestBack`, `TestGoesOn`, `TestInstallFails`; the exit check installs a release that cannot start |
| Changes that were made meanwhile come back or are lost, such as a session that somebody ended | While the server changes, nothing can be changed in Innkeeper but signing in and out | `TestNoChangesMeanwhile` |
| The text of a release attacks who reads it | The console shows the changes as plain text, and builds the links itself | `TestParse`, `Updates.test.tsx` |
| The daily question tells about the installation | It is a plain request for a public list, without version, name or number | `TestWhichRelease`, `TestDaily` (the server that takes GitHub's place looks at each question) |
| Someone keeps a server from hearing of a security fix | The page says when there last was an answer, and why there was none. See below | `TestNoAnswer` |
| Sigstore's library has a hole | Only `ik-update` has it in it. It runs for a minute, and only when somebody updates. It reads what comes from the network after a size limit | `go list -deps` of the other programs: none |

## Known gaps (accepted for now)

- **Staff who manage servers choose when, not what.** They can bring any newer signed release to the servers, a pre-release with less testing included, but only the newest one that GitHub lists.
- **Who controls the way to GitHub can hold back news of a release.** The page then says that there was no answer. If they answer with an old list, it does not: the list itself is not signed. What is installed always is.
- **The proof of a signature trusts Sigstore**: its certificate authority and its logs. That is what ADR-0015 chose over a key that somebody has to keep.
- **The new release's installer runs as root**, as it does by command line. It is among the signed files.
- **Going back loses the charts**, whose numbers are not in the copy of the database.
- The first real release has not been installed this way yet. The checks use releases of their own.
