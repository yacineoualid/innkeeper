# 0011. Durable jobs and transactional events

- **Status**: Accepted (2026-12-12)
- **Date**: 2026-12-12

## Context

ADR-0003 says that a change is one transaction: write the new spec revision and an **outbox event**, and let the orchestrator act on the event later. It also says that multi-step processes run as **durable jobs** in PostgreSQL, and the plan (§5) picks River for them. The agent work in P0 needs both: enrolling a node and creating a Linux user are changes that must reach a node even if the control plane restarts halfway.

The control plane also needs work that runs on a schedule. Expired sessions, sign-in attempts, invitations and recovery links stay in the database for ever today.

## Decision

1. **River runs the jobs.** River v0.51 (MPL-2.0) keeps jobs in the control plane's PostgreSQL database and uses the same pgx pool. Each `innkeeper-core` process runs a River client:
   - It starts with the server and stops with it, giving running jobs up to 10 seconds to finish.
   - One queue, `default`, with up to 10 jobs at a time. More queues come when a kind of work needs its own limit.
   - River elects a leader among the control plane processes. Only the leader runs periodic jobs and River's own maintenance, so several replicas are safe.
   - Failed jobs are retried with River's backoff, up to 10 attempts by default, then **discarded**.
   - River deletes finished jobs itself: completed and cancelled jobs after 1 day, discarded jobs after 30 days, so failures stay visible long enough to look into.

2. **River's tables are created by River's own migrator**, right after our goose migrations, under a PostgreSQL advisory lock. Copying River's SQL into our migration files would drift from the River version in `go.mod`; River's migrator always matches it. Our queries do not touch River's tables; the Jobs API goes through River's client.

3. **Jobs are added in the same transaction as the change that needs them.** The store gives code the open transaction, and River inserts the job in it. If the transaction rolls back, the job never existed; if it commits, the job will run, even after a crash.

4. **Events are the outbox.** `events.Publish(ctx, tx, event)` records that something happened, such as a spec changing revision. An event has a type, the ID of the object it is about and a small JSON payload of IDs and revisions. Code registers **subscribers** for event types at start-up. Publishing adds one River job per subscriber in the caller's transaction, so:
   - an event is delivered **at least once** to every subscriber that existed when it was published;
   - one failing subscriber is retried on its own, without holding up the others;
   - there is **no ordering** between events. Subscribers must be idempotent and read the current state (ADR-0003 revisions), not trust the payload to be the latest.

   There is no separate outbox table and dispatcher: River's transactional insert already gives what the outbox pattern needs. If a durable, ordered event log is needed later (live UI streams, webhooks), it will be a new table with its own ADR. The first events come with the agent work; this slice adds the mechanism and its tests.

5. **Housekeeping is a periodic job.** Every hour, `cleanup` deletes:
   - expired sign-in and confirmation attempts;
   - sessions that ended (signed out, revoked or expired) more than 30 days ago;
   - invitations, recovery links and setup links that were used, cancelled or expired more than 30 days ago.

   The audit log is never cleaned: it records what happened to these rows. Thirty days keeps recent history at hand for an investigation.

6. **Admins can see and act on jobs** through a new `innkeeper.jobs.v1.JobService`:
   - `ListJobs`, newest first, filtered by state, needs a new permission, `jobs.read`.
   - `RetryJob` and `CancelJob` need `jobs.manage`. Each writes an audit event in the same transaction as the change. They do not need step-up: they change no account and grant no access.
   - The roles from ADR-0010 gain: owner and system administrator both, auditor `jobs.read` only, billing and support neither.
   - The API returns each attempt's error message, but not the stack trace, which can show internal paths.

7. **No secrets in job arguments or job errors.** Arguments are stored in plain text and shown on the Jobs page to everyone with `jobs.read`. Jobs carry IDs and look secrets up when they run. Workers return errors that are safe to show.

## Consequences

- One more dependency with its own schema. Upgrading River can add tables or columns; its migrator applies them at start, like ours.
- River's tables live next to ours, so backups and restores of the control plane database include the jobs in flight.
- River uses PostgreSQL `LISTEN`/`NOTIFY` to wake workers. A connection pooler in transaction mode (PgBouncer) would break that; the HA guide must say so when it is written.
- Subscribers and workers must be idempotent. Tests run them twice.
- The Jobs page shows every job's arguments to `jobs.read` holders, which is why rule 7 exists.

## Alternatives considered

- **An outbox table and our own dispatcher**: the textbook pattern, but River already inserts in the caller's transaction, retries and records attempts. A dispatcher would duplicate that, and still need a queue behind it.
- **Our own job table**: little code at first, but retries, backoff, leader election, stuck-job rescue and cleanup are exactly what River already does and tests.
- **A message broker (NATS, Redis, RabbitMQ)**: one more service on every installation, and no transaction shared with the data, so a crash between commit and publish loses events.
- **Temporal or a similar workflow engine**: strong for long sagas, but a large extra service for single-server installations. River jobs can be chained into sagas when P3 needs them; revisit if that grows hard.
