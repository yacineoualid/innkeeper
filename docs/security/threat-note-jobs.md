# Threat note: jobs and events

This note covers the control plane's durable jobs, transactional events, housekeeping and the Jobs API and page ([ADR-0011](../adr/0011-jobs-and-events.md)).

It is listed for the external security audit.

## Assets

- Job arguments and errors: shown to staff with `jobs.read`, and kept in the database for up to 30 days.
- The work itself: soon jobs will change servers and hosting accounts, so retrying or cancelling one changes what happens to customers.
- Housekeeping: it deletes sessions, invitations and recovery links, so a mistake there could remove rows still in use.

## Threats and mitigations

| Threat | Mitigation | Test |
|---|---|---|
| Secrets leak through the Jobs page or the database | Job arguments carry IDs, never secrets; a job looks secrets up when it runs (package doc of `internal/jobs`, ADR-0011). The API returns error messages but not stack traces | `TestJobErrorsHaveNoTraces` (review rule for new jobs) |
| Reading or changing jobs without the right | `ListJobs` needs `jobs.read`; `RetryJob` and `CancelJob` need `jobs.manage`. Owners and system administrators hold both, auditors read only, billing and support neither | `TestServicePermissions`, `TestRoles`, `TestPrincipalPermissions` |
| A job change that leaves no trace | Retry and cancel write an audit event (who, from where, which job, its kind and state before) in the same transaction as the change. A refused change writes nothing | `TestCancelAndRetryJob`, `TestRetryRunningJob`, `TestChangeJobErrors` |
| Work done for a change that was rolled back, or lost after a commit | Jobs and events are inserted in the caller's transaction | `TestPublishDeliversAfterCommit`, `TestPublishRolledBackDeliversNothing` |
| One failing subscriber blocks or repeats others' work | Each subscriber gets its own job, retried alone. An event for a subscriber that no longer exists is cancelled, not retried | `TestFailingSubscriberRetriesAlone`, `TestEventForRemovedSubscriberIsCancelled` |
| An event delivered twice does the work twice | Delivery is at least once by design; every subscriber must be idempotent (ADR-0011) | – (review rule for new subscribers) |
| Housekeeping deletes rows still in use | It deletes only expired ceremonies, and sessions, invitations, recovery and setup links and join tokens that ended more than 30 days ago, in one transaction. The audit log is never cleaned | `TestCleanup` |
| Two control planes migrate the job tables at once | River's migrations run after ours under a PostgreSQL advisory lock | `TestMigrateConcurrently`, `TestMigrateIsIdempotent` |

## Known gaps (accepted for now)

- Job arguments are not checked for secrets automatically; the rule is enforced in review.
- Retrying a job runs the same input again. When jobs change servers, some will need step-up or a second look before a retry; revisit with the agent work.
- A job in River's tables can be changed by anyone with database access, without an audit event. The same holds for every table; the audit log's hash chain only covers its own rows.
