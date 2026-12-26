# Threat note: servers, enrollment and the agent stream

This note covers the internal certificate authority, the key-encryption key, join tokens, enrollment, the agent listener and its stream, certificate renewal and removal, and the Servers API and page ([ADR-0012](../adr/0012-node-enrollment-and-agent-stream.md)).

It is listed for the external security audit.

## Assets

- **The CA's private key.** It signs every server's certificate and the agent listener's certificate. Whoever holds it can pose as any server to the control plane, and as the control plane to every agent.
- **The key-encryption key** (`/var/lib/innkeeper/core/kek`), which seals the CA's key in the database.
- **Join tokens.** A token lets one machine become a server of the installation. Servers receive desired state, which already creates Linux users and will soon include customers' data and secrets. Desired state and accounts have their own [threat note](threat-note-accounts.md).
- **Each server's private key and certificate**, which identify it to the control plane.
- **The agent**, which runs as root on every server and changes users (and later services and the firewall) on the control plane's word.

## Threats and mitigations

| Threat | Mitigation | Test |
|---|---|---|
| A rogue machine joins with a guessed or stolen token | Tokens hold 256 random bits; only their SHA-256 is stored. A token works once (taken under a row lock), for one hour, and can be cancelled. Making one needs `nodes.manage` and step-up, or root on the control plane. Enrollment is rate limited per client address | `TestJoinTokens`, `TestEnroll`, `TestEnrollIsRateLimited`, `TestConsoleRules` |
| A joining server is sent to an impostor control plane | The token pins the SHA-256 of the CA's public key. The agent accepts the listener only if its chain reaches that CA and names the host it dialled. It then checks that the CA, the certificate and the node ID it gets back match the pin, its own key and each other | `TestPinnedTLSConfig`, `TestJoinChecksThePinnedCA` |
| A database dump or backup reveals the CA's key | The key is sealed with AES-256-GCM under a data key, itself sealed by the key-encryption key, which lives in a file outside the database. The file is created with mode 0600, and a group- or world-readable file is refused | `TestSealAndOpen`, `TestLoadOrCreate`, `TestNewKeepsTheCA` |
| A machine poses as a server | Node methods need a TLS 1.3 client certificate from the installation's CA naming the node (`urn:innkeeper:node:<id>`). The node must exist and not be removed, and the certificate's serial must be its current or previous one | `TestNodeMethodsNeedACertificate`, `TestRenewCertificate` |
| A removed server keeps working | Removal marks the node, refuses its certificate from then on and closes its open stream. A stream served by another process ends at the node's next message | `TestRemoveNode`, `TestRemovalSeenAtTheNextHeartbeat`, `TestAgent` |
| A stolen server certificate stays useful | Only the current and previous serials are accepted, and only the current certificate can renew. The agent renews every 20 days with a new key, so an old key stops working at the second renewal after it | `TestRenewCertificate`, `TestAgent` |
| A server certificate reaches the user API, or a user reaches node methods | Node certificates are for client authentication only. Node methods (`ACCESS_NODE`) are served only by the agent listener, which serves nothing else; the user API refuses them | `TestInterceptorRefusesNodeMethods`, `TestNodeMethodsNeedACertificate` |
| A broken or hostile agent fills the database or holds connections | Messages are capped at 1 MiB; facts are trimmed (256 characters per field, 32 list entries). One stream per node: a new one closes the old. A stream ends without a hello within 30 seconds or without a heartbeat for three intervals | `TestFactsAreTrimmed`, `TestNewStreamReplacesTheOld`, `TestStreamEndsWhenQuiet`, `TestStreamNeedsHello` |
| A server's host name injects text into the console | Names with control characters or over 253 bytes become "unnamed server"; the web app escapes all text | `TestNodeName` |
| Somebody restarts a server, or has it start in another way, who may not | Both need `nodes.manage` and a passkey used in the last 10 minutes, and are audited. A server gets no text from the control plane for this: only "on" or "off", and "restart" (ADR-0031) | `TestQuotas`, `TestRestartNode`, `TestConsoleRules` |
| An outdated agent misreads newer instructions | The control plane refuses an agent newer than itself, or more than one minor version older | `TestCheckAgent`, `TestStreamChecksTheAgentVersion` |
| Somebody takes the recovery kit who should not have it: it opens all backups, wherever they are | Only owners have the permission `recovery.kit`, and need a passkey used in the last 10 minutes. Taking it is audited, on the command line too. The key is sealed in the database, and never in a log or a program's arguments | `TestRecoveryKitRules`, `TestRecoveryKit`, `backup.sh own-backup` |
| The control plane's key and all passwords, gathered for the backup of Innkeeper itself, are read on the server | They are gathered in folders of mode `0700`, the control plane's and root's, and removed when the backup ends, also when it fails or was cut short. The service that copies them sees nothing else, and has no privilege. The agent follows no links where the control plane may write | `TestGatherOwn`, `TestOwnUnit`, `TestOwnBackup`, `TestOwnBackups`, `backup.sh own-backup` |
| Putting an older database of Innkeeper back makes the servers delete newer projects | The control plane notices that a server is ahead of it, or has its state from before the restore, and says `keep_others`: what it does not know stays on the server, and the agent names it in its log. What was still to be removed at the time of the backup is not removed | `TestDesiredStateCatchUp`, `TestDesiredStateAfterARestore`, `TestDesiredApply` |
| After a restore, a certificate is accepted that was replaced: the database no longer knows that | One that the database does not know is taken only if this installation's CA signed it, it is newer than the one that is known, and it is from before the restore. Only the server itself could renew it. A new server gets a new one, and the lost server's stop working. The same server keeps its own, if this CA signed it for this server | `TestCertificatesAfterARestore`, `TestRebuildOnTheSameServer` |
| Somebody who was shut out gets in again through an older database: a session that was ended | A restore ends all sessions; everybody signs in with a passkey again | `TestRebuildOnANewServer` |
| A rebuilt server shows projects without their data: an app over an empty database offers strangers its installer | In the transaction that readies the database, before any server connects, each project that is not on the server is held: closed to visitors, and nothing of it runs until its data is back. One without a backup stays closed until somebody decides | `TestRebuildOnANewServer`, `TestNewServer`, `rebuild.sh server-back` |
| `innkeeper-core restore` replaces the projects of a server that is in use | A project that is on the server stays as it is. A server with projects of another installation is refused, and so is one where a user stands in a project's way. All of that is looked at before anything is changed, and shown; without a `yes`, nothing happens | `TestSameServer`, `TestNothingChanges`, `rebuild.sh server-refuses` |
| What a restore reads from the backup, which is every secret, is read by others on the server | It is in a folder of root's, which goes when the command ends, also when it fails. The control plane's user may open the database's copy in it, and nothing else. restic runs in the agent's sandbox. Keys and passwords go through pipes and the environment, never as arguments | `TestNewServer`, `TestNothingChanges`, `rebuild.sh server-back` |
| Server keys are read on the server | The agent's state directory is mode 0700 and its files 0600, owned by root, each replaced atomically. The key and certificate share one file, so a renewal cannot leave them mismatched | `TestJoin`, `TestLoadIdentity`, `TestParseKeyPairChecksTheMatch` |
| A change to servers leaves no trace | Making and cancelling a token, a server joining and a removal write an audit event in the same transaction | `TestJoinTokens`, `TestIssueJoinTokenOnTheServer`, `TestEnroll`, `TestRemoveNode` |

## Known gaps (accepted for now)

- Whoever is root on some server and has the recovery kit and the backups can rebuild the installation there. That is what they are for.
- Staff who were removed after the backup are back after a restore, with their passkeys. Innkeeper cannot know of it; the command and the guide say to look at the staff first.
- Two servers that use the same backups, as when a lost server comes back, would remove each other's old backups. Innkeeper does not notice; the guide and the command say to keep the old one off.
- There is no revocation list. A stolen server key works until the server is removed or until its second renewal (up to 40 days). Removing the server stops it at once.
- The key-encryption key is a file on the control plane. It protects database dumps and backups, not a control plane whose root account is taken. A TPM or an external KMS comes later (plan §4.6).
- The CA is valid for 10 years. There is no procedure yet to replace it; every server would have to join again.
- While `innkeeperd join <token>` runs, other local users can see the token in the process list, until it is used up seconds later. `innkeeperd join -` reads it from standard input instead.
- A server that was taken over can have the control plane hold up to 64 MiB of what it sends, as its tunnels share one connection and nobody may take what comes through them. With less, one paused download cut the server off (`TestStalledTunnels`).
- The enrollment rate limit is per process and in memory, and uses the direct peer's address, like the other public methods.
- The address recorded for a server is the direct peer's: behind NAT it is the NAT's address.
