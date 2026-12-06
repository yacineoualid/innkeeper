# 0004. Agent transport and enrollment

- **Status**: Accepted
- **Date**: 2026-12-06

## Context

Every node runs the agent `innkeeperd` as root. Nodes may sit behind NAT, in other data centres or at other providers. The agent must receive desired state and commands quickly, report status, metrics and logs, and must not open an attack surface on the node.

## Decision

1. **The agent dials out**; it never listens on a public port. It keeps one long-lived bidirectional Connect stream (gRPC over HTTP/2) to the control plane.
2. **Mutual TLS** on a dedicated control-plane listener (default port **8444**). The control plane runs an internal certificate authority; the CA's private key is encrypted at rest (ADR-0007).
3. **Enrollment**:
   1. an admin creates a **join token** in the console (single use, valid for 1 hour by default, bound to the roles chosen for the node);
   2. `ik join <token>` (or the setup wizard) sends the token and a fresh key pair's certificate signing request;
   3. the control plane checks the token and returns a node certificate (valid 30 days) plus the CA certificate;
   4. the agent renews its certificate automatically when two thirds of its lifetime have passed.
   On the main server, the local agent is enrolled automatically during setup.
4. **Stream messages**:
   - control plane → agent: desired-state revisions for objects placed on the node, commands (restore, terminal, sync), configuration;
   - agent → control plane: status updates, facts and inventory, metrics, log batches, command output.
   Desired state is re-sent from the last acknowledged revision after a reconnect.
5. **Authorization**: a node can only read specs and secrets of objects placed on it.
6. **Version skew**: the control plane supports agents one minor version older, so upgrades can roll node by node.
7. The **web UI and public API** listen separately (default port **8443**, later behind the edge on 443).

## Consequences

- Works behind NAT and strict inbound firewalls; nodes only need outbound access to one port.
- A stolen node certificate gives access only to that node's objects and can be revoked.
- The control plane must handle many long-lived streams; Go and HTTP/2 handle this well.

## Alternatives considered

- **SSH from the control plane** (as many panels do): needs inbound SSH, credentials stored centrally, no streaming status.
- **A message broker** (NATS, RabbitMQ): good fan-out, but another service to run and secure on small installs.
- **Agents polling over HTTPS**: simple, but slow to react and wasteful.
