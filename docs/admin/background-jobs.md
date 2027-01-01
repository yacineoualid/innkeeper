# Background jobs

The control plane does some work in the background: housekeeping, what it sends to servers, backups, and emails. This guide covers the **Jobs** page, where you can see that work, retry it and stop it. The decisions behind it are in [ADR-0011](../adr/0011-jobs-and-events.md).

## How jobs work

- A job is saved in the database in the same step as the change that needs it. If the change is undone, so is the job; if the change is saved, the job runs even if the control plane restarts first.
- A job that fails is tried again, waiting longer each time, up to 10 attempts. After the last attempt it is marked **Failed** and stops.
- When something happens that other parts of Innkeeper care about, such as a site being created, the control plane publishes an *event*: one job for each part that wants it. They run separately, so one failing does not hold up the others. An event can be delivered more than once, never lost.
- Completed and cancelled jobs are deleted after a day. Failed jobs are kept for 30 days, so you can look into them.
- When the control plane stops, running jobs get 10 seconds to finish. Jobs that do not finish are tried again later.

## Housekeeping

Every hour, and when the control plane starts, a **Housekeeping** job deletes rows that are no longer needed:

- passkey ceremonies that have expired;
- sessions, invitations, recovery links, setup links and server join tokens that ended more than 30 days ago.

The audit log is never cleaned: it keeps the record of everything housekeeping deletes. Open a Housekeeping job's **Details** to see how many rows each run deleted.

## The Jobs page

Open **Settings → Jobs** in the Admin console. You need a role that can see jobs:

| Role | See jobs | Try them again or cancel them |
|---|---|---|
| Owner | yes | yes |
| System administrator | yes | yes |
| Auditor | yes | |
| Billing, Support | | |

The page lists recent jobs, newest first. Above the list, choose only those that fail, wait, run, are completed or cancelled. **Look again** shows what has changed since, and **Show older ones** goes further back.

Each job shows what it does, its state, how many attempts it has used and when it ran. **Details** shows its input, what it reported, and the error of each failed attempt. Error messages are shown; the program's internal details (stack traces) stay in the server log.

- **Try again** runs a failed or cancelled job again at once. A job that used all its attempts gets one more. Fix the cause first, or it will fail again.
- **Cancel** stops a job that has not finished. A running job is asked to stop and is cancelled when it does. You can have a cancelled job tried again later.

Both are recorded in the audit log as **Job retried** and **Job cancelled**.

## If something goes wrong

| Message or sign | What to do |
|---|---|
| A job keeps failing with the same error | Read the error in **Details**, fix the cause, then **Retry**. |
| "This job is running; wait for it to finish, or cancel it" | Wait, or cancel it first. |
| "This job has already finished" | Nothing to cancel. Refresh the page. |
| "No job has this ID" | The job was deleted after its retention time. Refresh the page. |
| "Your role does not include jobs" | Ask an owner for a role that includes it. |
| Housekeeping has not run for over an hour | Check that `innkeeper-core` is running: `systemctl status innkeeper-core`. |
