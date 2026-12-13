# Threat note: installer, setup and settings

This note covers the installer (`packaging/install/install.sh`), the setup answers and their secrets, the email health checks, finishing setup, the unattended answers file and the Settings page ([ADR-0014](../adr/0014-installer-setup-wizard-and-profiles.md)). The setup link itself is covered by the [identity threat note](threat-note-identity.md), and join tokens by the [servers threat note](threat-note-nodes.md).

It is listed for the external security audit.

## Assets

- **Settings secrets**: the S3 secret key for backups and the AI provider's key. Whoever holds the S3 key can read or delete every backup.
- **The setup answers**: business details (legal name, address, tax number), addresses and domains, the S3 endpoint and access key ID. They are not secret, but they include personal data and decide what later milestones configure.
- **This server's roles and the profile**, which decide what the control plane does and shows.
- **The installer**, which runs as root, installs packages and handles a join token.

## Threats and mitigations

| Threat | Mitigation | Test |
|---|---|---|
| A secret leaks through the API, the console or the audit log | Secrets are write-only: the API returns only whether each is set. Audit events name the secret, never its value | `TestSecrets` |
| A database dump or backup reveals the secrets | Each secret is sealed with AES-256-GCM under the key-encryption key, with its name as associated data, so one cannot be passed off as another. Without the key file, secrets are refused rather than stored in the clear | `TestSecrets`, `TestSealAndOpen` |
| Someone without the right role reads or changes setup | Reading needs `settings.read` (owner, system administrator, auditor); saving, the email checks and finishing need `settings.manage` (owner, system administrator). Every signed-in user sees only the profile and its features | `TestPrincipalPermissions`, `TestRuleOf` |
| A change to settings leaves no trace | Saving answers, storing or removing a secret, finishing and changing roles are audited in the same transaction, with the source (console or command line) | `TestSave`, `TestSecrets`, `TestFinish`, `TestUnattended` |
| Answers that later milestones will act on change under them | The purpose, the hosting model and this server's roles are refused once setup is finished. Saves and finishing lock the installation row, so two saves cannot interleave | `TestSave`, `TestFinish` |
| Finishing cuts a server off from its hosting accounts | A server with accounts keeps the web role; the control role is always kept | `TestFinishKeepsWebWithAccounts`, `TestFinishWithoutRoles` |
| Bad or hostile input is stored and later used in configuration | Every field is checked and tidied: host names, addresses, URLs, email addresses, country and currency codes, lengths, and no control characters. Secrets are at most 4096 characters, without control characters | `TestClean`, `TestCleanRefuses`, `TestCleanSecret` |
| The unattended file smuggles in secrets or unexpected values | The file is at most 64 KiB, one document, parsed strictly: unknown or repeated fields, aliases and the `done` list are refused. Secret field names are refused with a pointer to the secret files | `TestParseFile`, `TestParseFileRefuses`, `TestExampleFile` |
| The email checks are used to probe the network or tie up the server | They need `settings.manage`, dial only the mail servers of gmail.com and reverse-DNS names of the installation's own addresses, time out after 20 seconds, and run one at a time | `TestEmailChecks` |
| Tampered packages are installed | Downloads use HTTPS only (TLS 1.2 or later). Packages are checked against the release's `SHA256SUMS`, and `SHA256SUMS` against its signature when cosign is installed, before anything is installed. See the [releases threat note](threat-note-releases.md) | `TestPackageChecks` |
| The join token leaks on the server | The installer passes it to `innkeeperd join` through a pipe, never as an argument, and never logs it. The main server's own token is made and used at once, over loopback | Checked in a container with a stand-in for systemd |
| Secrets or the certificate key are left readable | The answers and secret files are copied for the `innkeeper` user into a 0750 directory (files 0640, group `innkeeper`), removed on exit. `core.env` and the TLS key are 0640, group `innkeeper`; the install log is 0600 | Checked in a container with a stand-in for systemd |
| The installer's test hook points it at other files | `INNKEEPER_INSTALL_TEST_ROOT` is honoured only with `--check`, which changes nothing | `TestChecks` |
| A server is moved to another installation by mistake | `--join` refuses a server that joined another installation unless `--force` is given | `TestChecks` |

## Known gaps (accepted for now)

- Without cosign on the server, `SHA256SUMS` comes from the same release as the packages, so it guards against corrupted downloads, not against a compromised release. See the [releases threat note](threat-note-releases.md).
- The installer itself is fetched by hand and run as root. People should read it or check its signature first; until the project domain exists it is published as a release asset.
- The installer opens the agent port (8444) to everyone when firewalld or ufw is on. The listener needs a client certificate or a join token, and enrolment is rate limited ([servers threat note](threat-note-nodes.md)).
- The answers are stored as plain JSON in the database. They hold business details, which are personal data: database backups must be protected like the database.
- The key-encryption key is a plain file on the control plane; see the [servers threat note](threat-note-nodes.md).
- The full install (packages, services, firewall) has run only in a container with a stand-in for systemd. It is checked on the test servers before P0 ends.
