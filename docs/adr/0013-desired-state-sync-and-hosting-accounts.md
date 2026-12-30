# 0013. Desired-state sync and hosting accounts

- **Status**: Accepted (2026-12-13)
- **Date**: 2026-12-12

## Context

ADR-0003 says every hosting object is a spec with a revision, applied by reconcilers on the nodes. ADR-0004 says desired state travels on the agent's stream and is re-sent from the last acknowledged revision after a reconnect. ADR-0012 built enrollment and the stream, and left desired state for this step.

P0 ends when an admin can create a resource-limited Linux user from the UI (plan §11.3). So the first object type is the **hosting account**: a Linux user with a cgroup slice (plan §7.3, ADR-0005). ADR-0005 stays *Proposed* until the isolation spike runs on real servers, but the parts of it that this step needs are known well enough to build now and check in the spike.

This ADR fixes how desired state is stored per node, how it reaches the agent, how the agent applies it and reports back, and what a hosting account is in P0.

## Decision

1. **Hosting accounts**
   - Staff with `hosting.manage` create them in the console (**Accounts**). Plans, orders and the Customer panel create them later. Until organisations own accounts (with plans), accounts belong to the installation.
   - **Name**: 3 to 16 characters: a lowercase letter, then lowercase letters and digits. Reserved names (system users and service accounts such as `root`, `admin`, `www-data`, `mysql`, `innkeeper`) are refused. A name is unique among accounts that are not deleted yet.
   - **UID**: from a PostgreSQL sequence over 100000–199999 (ADR-0005), never reused. The group has the same name and GID = UID. The UID is the same on every server, so an account can move later without changing file owners.
   - **Home**: `/home/<name>`, owned by the account, mode 0750. **Shell**: `/usr/sbin/nologin`, until SSH arrives with `ik-cage` (P1).
   - **Limits** in P0:
     - CPU: a percentage of one core, 10 to 6400, default 100 (`CPUQuota`);
     - memory: 128 MiB to 256 GiB, default 1 GiB (`MemoryMax`; `MemoryHigh` is 90% of it; no swap, `MemorySwapMax=0`);
     - processes: 10 to 10,000, default 100 (`TasksMax`).

     IO limits wait for the spike, because they need a block device per setting.
   - **Placement**: the person chooses a server, or Innkeeper does. Only servers that are not removed and have the **web** role count. Innkeeper prefers servers that are online, then the one with the fewest accounts, then the one that joined first. In P0 an account stays on its server; moving accounts comes with migration (plan §7.14).
   - **Removal** needs step-up. The account is marked as being removed, and its server deletes the Linux user, its group, its home directory and its limits. When the server reports this done, the account is deleted and its name is free again. An account whose server was removed is deleted at once. There is no grace period or final backup yet; with backups (plan §7.11), termination becomes a job that takes a final backup first.
   - **Permissions**: `hosting.read` (owner, system administrator, billing, support, auditor) and `hosting.manage` (owner, system administrator). Creating, changing and removing an account are audited.

2. **Desired state per node**
   - The table `node_objects` holds one row per object placed on a node: the kind (`account`), the object's ID, its **generation**, its spec as protobuf bytes, the node **revision** of the row's last change, a deleted flag, and the status the node last reported.
   - The **generation** is the object's own version: it goes up by one on every change to its spec. Status reports name the generation they saw, so the UI can tell "applied" from "being applied".
   - Each node has a **revision** counter. A change to a node's rows takes the next revision while holding the node's row lock, in the same transaction as the change. So one node's revisions are in commit order, and "every row after revision N" never misses a change. (A single sequence for all nodes would not give this: a transaction can take a lower number and commit later.)
   - The row holds a snapshot of the spec for the node, not a pointer to the object. The node gets exactly what the generation says, and the spec message holds only what the node needs. Spec messages live in the agent contract (`innkeeper.agent.v1`), one per kind.
   - Taking an object off a node leaves a **tombstone**: the row is marked deleted, with a new revision. When the node reports the object deleted, the row goes, and the node's **compacted revision** moves up to the tombstone's revision.
   - A node is only sent its own rows, and the control plane only accepts statuses for them (ADR-0004 §5).

3. **The orchestrator**
   - An API handler writes the object (a new generation), its audit event and an outbox event (`hosting.account_changed`) in one transaction (ADR-0003, ADR-0011). It calls no node.
   - A job subscribed to that event reads the object as it is now, and writes the node's row when the generation or the deleted flag changed. Otherwise it changes nothing, so a repeated delivery is harmless. After the commit, it wakes the node's stream.
   - In P0 the API handler, not the orchestrator, chooses the server, so the person sees "no web server" at once. The scheduler (plan §7.2) moves into the orchestrator with rebalancing.

4. **The stream** (`AgentService.Connect`)
   - `Hello` gains the revision of the agent's cached desired state (0 when it has none).
   - After `Welcome`, the control plane sends `DesiredState` messages: up to 100 objects each, with the revision they bring the node to. The last message of a catch-up says `synced`.
   - The first message says `replace` when the agent's revision is 0, higher than the node's revision (the database was restored from an older backup), or lower than the compacted revision. Then the messages up to `synced` are the node's whole desired state without tombstones, and the agent deletes whatever else it holds.
   - *Changed on 2026-12-23 (slice 9), accepted by the owner the same day*: not in the second case. When the database was restored from an older backup, the message also says `keep_others`: what it does not name may be newer than the backup, such as a project with its files. It stays on the server, and the agent forgets it and names it in its log. The control plane skips as many user IDs as it is revisions behind (at most 1000 beyond the highest it knows), so that no new account gets the ID of one that stayed.
   - *Added on 2026-12-23 (slice 9), accepted by the owner on 2026-12-24*: comparing revisions only works until the restored database has caught up with the server's revision, and then a server would miss changes without anybody noticing. So `innkeeper-core restore` gives each node a new revision, higher than any before: the time in milliseconds. A node with a lower one gets a reset with `keep_others`. The restore also forgets what the servers were still to remove, as it may have come back since: nothing is removed from a server because of an old database.
   - After the catch-up, the stream sends new rows when the orchestrator wakes it, and also looks for them at every heartbeat. With one control-plane process, a change reaches the node within about a second; the heartbeat check bounds it to 30 seconds if a wake-up is missed.
   - The agent saves each message to disk, then acknowledges its revision (`DesiredAck`). The control plane records the acknowledged revision.
   - The agent reports each object with `ObjectStatus`: the generation it applied, a state, a reason code and a message. The states are **progressing**, **ready**, **degraded** (applied in part), **failed** and **deleted**. ADR-0003 named conditions (`Ready`, `Progressing`, `Degraded`); one state with a reason covers what P0 needs.
   - On every new stream, the agent sends the status of every object again, so the control plane catches up after an outage.
   - On every new stream, the control plane also sends again the tombstones the agent already has but has not confirmed. A confirmation lost with a broken stream would otherwise leave an account *Removing* for ever; removing something that is already gone only confirms it.

5. **The agent**
   - It keeps desired state in `desired.json` in its state directory (mode 0600, replaced atomically): the revision, the objects, and whether a reset is under way. It keeps reconciling from this file while the control plane is unreachable (ADR-0003 §5).
   - One reconciler per kind. Objects are reconciled one at a time: when they change, at start, and every 10 minutes, to repair drift. *(Added with the [exit check of P4](0072-the-exit-check-of-p4-and-v0.4.md): with 300 projects, that round took more than two minutes, and a new site waited for its end. What is new goes first now, and one in eight turns is the round's, so that it ends. During it, a reconciler that sets something up for all its objects at once, such as Apache for all sites, believes for half a minute what it has just seen.)* An object of a kind the agent does not know is reported **failed** (`UnknownKind`).
   - The **account reconciler**:
     - checks the name and the UID range again before using them;
     - creates the group and the user with `groupadd` and `useradd`, with fixed IDs, and fixes drift with `usermod`. The shadow tools handle locking, the shadow files and SELinux labels, which writing `/etc/passwd` directly would not;
     - never touches a user or group of that name with another ID, or an ID held by another name, and reports **failed** (`NameTaken`, `IdTaken`);
     - sets the home directory's owner and mode;
     - writes the limits to `/etc/systemd/system/user-<uid>.slice.d/50-innkeeper.conf` and runs `systemctl daemon-reload` when the file changed (ADR-0005 §2). If the reload fails, it removes the file, so the retry writes it again and reloads. Without systemd (a container or a development machine), the file is still written, but the account is **degraded** (`NoSystemd`);
     - on deletion: removes the drop-in, runs `userdel --remove` only for a user with the spec's UID, then removes the group if it is left.
   - The isolation spike checks this on Ubuntu 24.04 and AlmaLinux 9, including whether a reload applies new limits to a running slice.

6. **The console**
   - **Hosting accounts** lists the accounts with their server, limits and state: *Waiting* (not on its server yet), *Applying*, *Ready*, *Degraded* (applied in part), *Failed* (both with the server's message), *Removing* or *Server removed*.
   - Staff with `hosting.manage` can create an account, change its limits and remove it.

## Consequences

- One path for every future object type: a spec message, a reconciler and a console page. Database users, sites and mailboxes follow the same pattern.
- A node that was offline catches up from where it stopped; a node whose cache was lost, or a control plane restored from an older backup, gets a full reset rather than a silent gap.
- Changes are applied even when the control plane is down, and drift is repaired every 10 minutes.
- With several control-plane processes (after 1.0), a wake-up must reach the process that holds the node's stream: PostgreSQL notifications, as River already uses. Until then the heartbeat check bounds the delay.
- `desired.json` is rewritten for every message. That is fine for thousands of objects per node; a local key-value store can replace it if needed.
- If an agent loses its state directory, the Linux users it created stay on the server. A later step adds a sweep of the reserved UID range.
- Removing an account deletes its files at once, with no backup yet. The console says so before it asks for step-up.

## Alternatives considered

- **Read the object at send time** instead of keeping a snapshot per node: status could not name a known generation, and moving an object needs a per-node tombstone anyway.
- **One global sequence for revisions**: concurrent transactions commit out of order, so a node could skip a change for good.
- **Send the whole desired state on every connection**: simplest, but heavy for nodes with many objects. It is kept as the reset.
- **Edit `/etc/passwd`, `/etc/shadow` and `/etc/group` from Go**: no locking against other tools, and no SELinux labels on AlmaLinux.
- **`systemctl set-property`**: applies at once, but keeps its own drop-ins under `/etc/systemd/system.control`. One file of our own is easier to check for drift and to remove.
- **Placement in the orchestrator** now: matches ADR-0003 more closely, but the person would learn only later that no web server exists.
