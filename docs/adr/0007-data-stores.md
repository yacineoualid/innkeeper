# 0007. Data stores

- **Status**: Accepted
- **Date**: 2026-12-06

## Context

The control plane stores money (invoices, payments, ledger), identities, desired state, jobs and audit records. It must run on a small single server and scale to large clusters. Fewer services mean fewer things for small hosts to operate.

## Decision

1. **PostgreSQL** is the single source of truth for business data, specs and status, jobs, the event outbox, the audit log and the AI retrieval index.
   - Version 16 or later. Both MVP operating systems ship 16; newer versions come from the PostgreSQL project's own repositories.
   - On a single server, Innkeeper installs and manages a local PostgreSQL; large installs can point to an external one.
2. **Access**: `pgx` driver, SQL written by hand and compiled to typed Go with **sqlc**. No ORM.
3. **Migrations**: forward-only SQL files applied by **goose** at startup, after an automatic backup.
4. **Jobs**: **River** (jobs in PostgreSQL, enqueued in the same transaction as the data that triggers them).
5. **Search and AI retrieval**: PostgreSQL full-text search and **pgvector**.
6. **Metrics and logs**: **VictoriaMetrics** and **VictoriaLogs** (single binaries, low memory), installed by the control role.
7. **Secrets** (database passwords, gateway and AI keys, the internal CA key):
   - envelope encryption: each secret is encrypted with a data key (AES-256-GCM), and data keys are encrypted with a key-encryption key;
   - the key-encryption key lives in a root-only file by default, with optional TPM sealing or an external KMS (OpenBao or HashiCorp Vault transit);
   - the setup wizard produces a **recovery kit** containing the key-encryption key backup.
8. **Files** (attachments, invoice PDFs, downloads): local disk by default, or S3-compatible storage.
9. Money is stored as integer minor units with an ISO 4217 currency code.

## Consequences

- One database to back up, monitor and secure.
- Strong transactional guarantees for billing.
- Hand-written SQL is reviewable and fast; sqlc keeps it type-safe.

## Alternatives considered

- **MariaDB/MySQL**: familiar to hosting staff, but weaker for JSON, transactional DDL and extensions such as pgvector.
- **An ORM** (GORM, ent): faster at first, harder to optimise and review later.
- **A separate queue (Redis, NATS) for jobs**: extra service, and jobs could get out of step with the data.
