# 0003. Desired state and reconciliation

- **Status**: Accepted
- **Date**: 2026-12-06

## Context

Innkeeper manages thousands of objects (accounts, sites, databases, mailboxes, zones, certificates) across many nodes. Commands that are sent once and forgotten leave servers in unknown states after a crash, a timeout or a manual edit. Live migration, rebalancing and moving roles between nodes must be ordinary operations.

## Decision

1. Every hosting object is stored in PostgreSQL as a **spec** (desired state) with a monotonically increasing **revision**, and a **status** (observed state) reported by the node that owns it.
2. A change is one transaction: validate, write the new spec revision, write an **outbox event**. Nothing calls a node directly from an API handler.
3. The **orchestrator** reads outbox events, decides placement (which node or nodes own the object) and pushes the new revision to the relevant agents (ADR-0004).
4. Agents run one **reconciler per object type**. A reconciler:
   - is idempotent: running it twice with the same spec changes nothing the second time;
   - compares desired and actual state and applies only the difference;
   - reports status conditions (`Ready`, `Progressing`, `Degraded`) with a reason and message;
   - runs again periodically to detect and repair drift.
5. Agents keep the last desired state on local disk, so hosting keeps running and keeps being repaired while the control plane is unreachable.
6. Multi-step business processes (order → payment → provision → welcome email, migrations, terminations) are **durable jobs** in PostgreSQL (River) structured as sagas with compensating steps.
7. Users see progress live: status changes are streamed to the UI.

## Consequences

- Retries and crash recovery are safe by design.
- Every node can be rebuilt from the control plane's specs plus backups.
- Reconcilers must be written carefully and tested on real systems; this is where most of the agent's complexity lives.
- Some operations are naturally imperative (restore a backup, open a terminal). They are modelled as **commands** with their own job records, not as specs.

## Alternatives considered

- **Imperative RPCs to nodes** (as WHMCS calls WHM): simple at first, fragile at scale, no drift repair.
- **Configuration management tools** (Ansible, Salt) under the hood: slow for per-account changes, hard to report fine-grained status, another runtime to ship.
- **Kubernetes as the substrate**: strong reconciliation model, but far too heavy for single-server installs and a poor fit for classic shared hosting.
