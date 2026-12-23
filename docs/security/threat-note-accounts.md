# Threat note: desired state and hosting accounts

This note covers desired-state sync between the control plane and agents, object status reports, and hosting accounts: the Hosting API and page, the sync job, and the account reconciler on each server ([ADR-0013](../adr/0013-desired-state-sync-and-hosting-accounts.md)). Enrollment, node certificates and the stream itself are in the [servers threat note](threat-note-nodes.md).

It is listed for the external security audit.

## Assets

- **Customers' files** in account home directories. Removing an account deletes them. Its backups, if there are any, stay ([Backups](../admin/backups.md)).
- **The servers' users and groups.** The agent runs `useradd`, `usermod`, `userdel` and `groupdel` as root on the control plane's word, and writes systemd files.
- **Each server's desired state**, held in `node_objects` and in the agent's `desired.json`. Later it will carry customers' configuration and secrets.
- **Resource limits**, which keep one account from starving the others on a server.

## Threats and mitigations

| Threat | Mitigation | Test |
|---|---|---|
| A staff member deletes a customer's files by mistake or on purpose | Creating, changing and removing accounts needs `hosting.manage` (owner and system administrator only). Removal also needs step-up, and the page warns that files are deleted with no backup. Every change is audited in the same transaction, limits changes with old and new values | `TestConsoleRules`, `TestCreateAccount`, `TestAccountLifecycle`, `AccountList.test.tsx` |
| A crafted name or ID makes the agent run commands with hostile arguments or touch paths outside `/home` | The control plane accepts only names matching `^[a-z][a-z0-9]{2,15}$` that are not reserved, and allocates IDs itself. The agent checks the name and the ID range again before any command. Commands run without a shell, with a fixed argument list, and a name cannot start with a dash | `TestCheckName`, `TestCheckUID`, `TestCreateAccount`, `TestAccountsRefuse` |
| The agent takes over or deletes a system user, such as `root` or `www-data` | Reserved names are refused. Account IDs come from 100000 to 199999 only. The agent never changes a user or group whose name or ID belongs to someone else, and deletes a user only if it has the account's ID | `TestAccountsRefuse`, `TestAccountsDelete`, `TestRealAccount` |
| A home directory replaced by a link makes the agent give away or delete another directory | The home is checked with `lstat` and must be a real directory; ownership is set with `lchown`. A leftover home is removed only if it is a directory still owned by the account's ID | `TestAccountsDoNotFollowLinks`, `TestAccountsDelete` |
| One account reads another's files | Each home directory is owned by its account with mode `0750`, and the agent puts the mode back if it changes. Accounts have no login shell yet | `TestAccountsApply`, `TestRealAccount` |
| One account starves the others | Each account's slice has CPU, memory, swap (none) and process limits within fixed ranges. The drop-in is root's, mode `0644`, and is rewritten if edited | `TestAccountsApply`, `TestDropInContent`, `TestCreateAccount` |
| Putting a backup back makes root write outside the project (ADR-0028, decision 7): the project swaps a folder for a link meanwhile, or the backup holds hostile names, links or devices | Files are written by the project's own user, in its cage, by a program that puts a file only into a folder that it made itself, and leaves out FIFOs, devices and set-user-ID bits. Root only makes folders, gives them the project's owner, and has one take another's place, on open folders and without following a link. What is gathered is in a folder that only the project may enter | `TestUnpack`, `TestRestoreFails`, `TestRestoreSwap`; `restore.sh restore-swap` |
| Someone reads another project's backup | A backup is read by its own ID with `hosting.manage`; the server gets that project's repository and password only, and reads it in a sandbox that sees nothing else. The paths are checked in the control plane and on the server. Restores and downloads are audited (`backup.restore_started`, `backup.download_started`) | `TestReader`, `TestReadProperties`, `TestRestoreRefuses`, `TestListBackupContents`, `TestDownloadBackup` |
| A download from a backup reaches somebody else, or runs in the panel | The link works once, for a minute, for the person and the session that asked. The file comes as an attachment that no browser opens as a page. Innkeeper's own rows in a backup, with sealed secrets, cannot be downloaded. Nothing is written to a disk on the way | `TestLinks`, `TestDownload`, `TestBackupDownload`; the browser test (a link without the session, paths out of the home) |
| Downloads keep a server busy | Three at a time per server, apart from what restores and the panel read. One that nobody takes anything of for ten minutes ends, and so does its program on the server | `TestDownloadBackup`, `TestDownloadStalls` |
| A server reports statuses for objects it does not have, or floods the database | The node comes from its certificate, and a status updates only that node's own rows. Kind, ID and state are checked (the stream ends on a bad one); reason and message are cut to 64 and 1,000 characters | `TestDesiredState`, `TestObjectStatusIsChecked` |
| Lost, repeated or reordered messages leave a server with stale state, or bring back a removed account | Revisions rise under the node's row lock, so they follow commit order. The agent saves before it acks. An agent too far behind gets a full replacement; tombstones stay until the server reports the object deleted and are sent again at each connect. Older generations are ignored | `TestDesiredStateCatchUp`, `TestDesiredState`, `TestDesiredStateBatches`, `TestDesiredApply`, `TestAccountEndToEnd` |
| A change is written for a removed server | Writing desired state takes the node's row lock and refuses a removed node. Accounts on a removed server can only be removed, which changes nothing on it | `TestPutOnARemovedNode`, `TestRemovalWithoutAServer`, `TestAccountState` |
| `desired.json` is read or changed on the server | It lives in the agent's state directory (mode `0700`), with mode `0600`, replaced atomically. A file written for another node ID is ignored | `TestDesiredApply` |
| A removed account keeps running, or its processes stop the removal for good (`userdel` refuses a user that still runs a process) | Before deleting the user, the agent stops the account's slice, so its services stop instead of restarting, then kills every process left whose real, effective, saved or file-system UID is the account's. Only when the user with the account's name has the account's ID: a UID held by someone else is never touched | `TestAccountsDeleteEndsProcesses`, `TestProcKiller`, `TestRealAccount`, the browser test in the server checks |
| A failed `daemon-reload` leaves old limits in force while the account shows ready | The drop-in is removed when the reload fails, so the retry writes it and reloads again | `TestAccountsApply` |

## Known gaps (accepted for now)

- Removing an account deletes its files. What was backed up the night before stays, and is put back by hand until removed projects can be restored (ADR-0028).
- The agent does what the control plane asks. A control plane taken over can delete every account on every server. Signed desired state is not planned yet.
- Limits are systemd slice settings only. The rest of the isolation model (the bubblewrap cage, disk quotas, SELinux) waits for the isolation spike (ADR-0005). The server checks ([testing](../testing.md)) show that a reload applies new limits to a slice whose processes already run, on systemd 255 (Ubuntu 24.04) and 252 (AlmaLinux 9).
- Removing a server leaves its accounts' users and files on it.
- A refused account creation can use up an ID. The range holds 100,000 IDs, so this is harmless, but IDs have gaps.
