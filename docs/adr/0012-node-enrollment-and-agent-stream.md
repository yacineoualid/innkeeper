# 0012. Node enrollment, the internal CA and the agent stream

- **Status**: Accepted (2026-12-12)
- **Date**: 2026-12-12

## Context

ADR-0004 decided how agents talk to the control plane: the agent dials out, a single-use join token enrols it, an internal certificate authority issues node certificates, and one mutual-TLS stream carries everything. Before writing the code, P0 needs these details settled:

- where the CA's private key lives;
- how a fresh node can trust the control plane before it has the CA certificate, on a server that may have no DNS name or public certificate yet;
- what a join token holds;
- how a node is identified on every call, and how it is removed;
- what the stream carries in its first version;
- who may add and remove servers.

Desired-state sync and the first reconciler come next, on top of this. They are not decided here.

## Decision

1. **The internal CA**
   - The control plane creates one CA at its first start: an ECDSA P-256 key and a self-signed certificate, valid 10 years, named "Innkeeper internal CA".
   - Its certificate is stored in PostgreSQL in plain form. Its private key is stored there too, sealed with envelope encryption (ADR-0007): a fresh AES-256-GCM data key per secret, and the data key sealed by a **key-encryption key** (KEK).
   - The KEK is 32 random bytes in `/var/lib/innkeeper/core/kek` (mode 0600, the `innkeeper` user), created at first start. TPM sealing and an external KMS come later. The setup wizard's recovery kit will hold a copy; until then, the admin guide tells admins to back the file up.
   - A database that holds a CA sealed with another KEK stops the control plane with a clear error. It never makes a second CA silently, because that would cut off every node.
   - The agent listener's server certificate is issued by the CA at start and kept in memory: valid 90 days and renewed in the background. It names the host of the agent address (below), plus `localhost`, `127.0.0.1` and `::1` for the main server's own agent.

2. **The agent listener**
   - A separate listener, default `:8444` (`--agent-listen`), TLS 1.3 only, HTTP/2. It serves only the enrollment and agent services. The web UI and API listener never serves them, and the agent listener never serves the user API.
   - Nodes reach it at the **agent address** (`--agent-address`, default the host of the public URL with port 8444, or `localhost:8444` without one). It goes into join tokens and the server certificate.
   - Client certificates are optional at the TLS level, because enrollment has none yet. A new access rule in the API contract, `ACCESS_NODE`, marks the methods for enrolled nodes. The agent listener refuses an `ACCESS_NODE` call without a certificate from the internal CA. On every call, and at the start of every stream, it checks that the node is still enrolled and that the certificate is the node's current or previous one.

3. **Join tokens**
   - Staff with `nodes.manage` create one in the console (**Servers → Add a server**) after a passkey confirmation (step-up). Root on the main server can also create one with `innkeeper-core join-token`, for the installer and for the main server's own agent.
   - The secret has 256 bits and is stored as its SHA-256. A token works once, for 1 hour, and can be cancelled. It names the roles chosen for the node (plan §4.4); placement will use them later.
   - The text the admin copies is `ikjoin_` followed by base64url-encoded JSON holding: a format version, the agent address, the secret, and the SHA-256 fingerprint of the CA's public key (SubjectPublicKeyInfo).
   - The pinned fingerprint lets a fresh node trust the control plane without a DNS name, a public certificate or trust on first use.

4. **Enrollment**
   - The command is `innkeeperd join <token>`, as root. ADR-0004 named it `ik join`. The agent owns its key and its state directory, while `ik` acts for a person through the API, so the command belongs to the agent.
   - The agent makes a P-256 key that never leaves the node. It dials the agent address and accepts the server only if its chain ends at a CA whose key has the pinned fingerprint. It then calls `EnrollmentService.Enroll` with the secret, a certificate signing request, its version and its facts.
   - The control plane uses up the token in one transaction under a row lock, creates the node, and signs a node certificate:
     - valid 30 days, for client authentication only;
     - the node ID as the subject and as a URI (`urn:innkeeper:node:<id>`);
     - a random 128-bit serial.

     The same transaction writes a `nodes.node_enrolled` audit event (no user; the node's address, the token and who created it).
   - The agent writes `node.pem` (its key and certificate in one file, so a renewal replaces both together), `ca.crt` and `node.json` (node ID, agent address) to `/var/lib/innkeeper/agent`, mode 0600, each replaced atomically. `node.json` is written last: once it exists, the node has joined.
   - A running agent that is not enrolled waits and checks for these files every few seconds, so the node connects within seconds of `join`.
   - Joining an enrolled node again needs `--force`.
   - `Enroll` is public on the agent listener and rate limited like the other public methods (ADR-0009).

5. **Certificate renewal**
   - When two thirds of the certificate's lifetime has passed (after 20 days), the agent calls `AgentService.RenewCertificate` with its current certificate and a request for a new key.
   - The control plane keeps the current and previous serial, so a stream opened with the old certificate keeps working until that certificate expires.
   - A node that stays offline past expiry must be joined again.
   - *Changed on 2026-12-23 (slice 9), accepted by the owner on 2026-12-24*: after the database was put back from a backup with `innkeeper-core restore` (ADR-0028, decision 11), the control plane also takes a certificate that it does not know, if its own CA signed it after the one that it knows and before the restore. The node renewed it in between. Without that, every server that did so would have to be joined again as a new one, without its projects. A new server that takes the place of a lost one gets a new certificate, and the old ones stop working. The same server keeps its own.

6. **The stream** (`AgentService.Connect`, bidirectional)
   - The agent opens with `Hello`: its version and facts. It then sends a heartbeat every 30 seconds, and its facts again when they change.
   - The control plane answers `Welcome`: the node ID, its own version and the heartbeat interval.
   - Version skew (ADR-0004): the control plane refuses an agent newer than itself, or more than one minor version older. Development builds are always accepted.
   - The control plane records the agent version, the facts, the address and the last-seen time. A node counts as **online** while its last heartbeat is under 90 seconds old.
   - The agent reconnects after any failure with exponential backoff: 1 second, doubling up to 60 seconds, with jitter.
   - Desired-state revisions, status reports and commands join this stream in the next step.

7. **Permissions and audit**
   - New permissions:
     - `nodes.read`: owner, system administrator, support and auditor;
     - `nodes.manage`: owner and system administrator.
   - Creating a join token and removing a node need step-up.
   - These are audited: join token created, join token cancelled, node enrolled and node removed.

8. **Removing a node**
   - The node is marked removed, its certificate is refused from then on, and its open stream is closed.
   - Nothing on the node is changed in this step. The agent logs that it was removed and waits to be joined again.
   - The node's row stays, for history.

## Consequences

- A fresh server can join with no DNS name and no public certificate. Only TCP port 8444 on the control plane must be reachable from the nodes.
- The KEK file is now critical: without it, the CA key cannot be opened and every node must join again. Until the recovery kit exists, backing it up is a manual step.
- Revocation is a database check on every call, with no CRL or OCSP, because only the control plane verifies node certificates.
- In P0 there is one control-plane process. With several processes after 1.0, a node's stream lands on one of them. "Online" comes from the database, so it still holds; closing a stream on removal will need a notice between processes.
- The CA expires after 10 years. Rotating it (a new CA trusted alongside the old) is future work.

## Alternatives considered

- **Trust on first use** of the control plane's certificate at join time: simple, but open to a man in the middle at exactly the moment that matters.
- **A public certificate (ACME) on port 8444**: needs a DNS name, which a fresh server may not have (ADR-0009's open question). It would also make node trust depend on the web PKI.
- **The CA key in a file** instead of the database: one less moving part today, but a second source of truth once the control plane is replicated, and against ADR-0007.
- **Short-lived certificates without renewal, re-issued on each connect**: needs another credential to authenticate the re-issue, which brings back the problem the certificate solves.
- **`ik join`** as in ADR-0004: see decision 4.
