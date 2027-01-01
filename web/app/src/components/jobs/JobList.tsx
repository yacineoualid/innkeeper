// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useInfiniteQuery, useTransport } from "@connectrpc/connect-query";
import { type Job, JobService, JobState } from "@innkeeper/api";
import {
  Badge,
  Button,
  EmptyState,
  Notice,
  PageHead,
  SegmentedControl,
  Skeleton,
} from "@innkeeper/ui";
import { ListChecks, RefreshCw } from "lucide-react";
import { type ReactNode, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";
import {
  canCancel,
  describeJob,
  describeState,
  filterStates,
  type JobFilterId,
  jobFilters,
  lastError,
  offersRetry,
  prettyJson,
} from "../../lib/jobs.ts";

const pageSize = 50;

/** The control plane's background jobs, newest first, with retry and cancel for managers. */
export function JobList({ canManage }: { canManage: boolean }) {
  const [filter, setFilter] = useState<JobFilterId>("all");
  const {
    data,
    error,
    isPending,
    isRefetching,
    refetch,
    fetchNextPage,
    hasNextPage,
    isFetchingNextPage,
  } = useInfiniteQuery(
    JobService.method.listJobs,
    { pageSize, beforeId: 0n, states: filterStates(filter) },
    {
      pageParamKey: "beforeId",
      getNextPageParam: (last) => (last.nextBeforeId === 0n ? undefined : last.nextBeforeId),
    },
  );
  const jobs = data?.pages.flatMap((p) => p.jobs) ?? [];

  return (
    <div className="flex flex-col gap-5">
      <PageHead title="Jobs">
        What Innkeeper does in the background. One that fails is tried again, with longer and longer
        waits. Finished ones are kept for a day, and failed ones for 30 days.
      </PageHead>
      <div className="flex flex-wrap items-end justify-between gap-3">
        <SegmentedControl
          legend="Which jobs"
          hideLegend
          name="which-jobs"
          value={filter}
          onChange={setFilter}
          options={jobFilters.map((f) => ({ value: f.id, label: f.label }))}
        />
        <Button busy={isRefetching} onClick={() => void refetch()}>
          {!isRefetching && <RefreshCw aria-hidden size={14} />}
          Look again
        </Button>
      </div>
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {isPending && <Skeleton className="h-64" />}
      {data && jobs.length === 0 && (
        <EmptyState icon={<ListChecks size={28} />} title="None is like that">
          {filter === "failing" ? "So nothing is wrong here." : "Jobs come by themselves."}
        </EmptyState>
      )}
      {jobs.length > 0 && (
        <ul
          aria-label="Jobs"
          className="divide-y divide-line rounded-xl border border-line bg-surface px-4 text-sm sm:px-5"
        >
          {jobs.map((j) => (
            <JobItem
              key={j.id.toString()}
              job={j}
              canManage={canManage}
              onChange={() => void refetch()}
            />
          ))}
        </ul>
      )}
      {hasNextPage && (
        <div>
          <Button busy={isFetchingNextPage} onClick={() => void fetchNextPage()}>
            Show older ones
          </Button>
        </div>
      )}
    </div>
  );
}

function JobItem({
  job,
  canManage,
  onChange,
}: {
  job: Job;
  canManage: boolean;
  onChange: () => void;
}) {
  const transport = useTransport();
  const [busy, setBusy] = useState<"retry" | "cancel">();
  const [error, setError] = useState<string>();
  const id = job.id.toString();
  const failure = lastError(job);

  async function act(action: "retry" | "cancel") {
    setBusy(action);
    setError(undefined);
    try {
      const client = createClient(JobService, transport);
      if (action === "retry") await client.retryJob({ id: job.id });
      else await client.cancelJob({ id: job.id });
      onChange();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(undefined);
    }
  }

  return (
    <li className="flex flex-col gap-2 py-3">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="min-w-0">
          <p className="font-semibold break-words">{describeJob(job)}</p>
          <p className="font-mono text-xs text-fg-muted">
            {job.kind} #{id}
          </p>
        </div>
        <div className="flex flex-wrap items-center gap-3">
          <StateBadge state={job.state} />{" "}
          <span className="text-xs text-fg-muted">
            Attempt {job.attempt} of {job.maxAttempts}
          </span>{" "}
          {canManage && offersRetry(job) && (
            <Button
              size="sm"
              busy={busy === "retry"}
              disabled={busy !== undefined}
              onClick={() => void act("retry")}
              aria-label={`Try again: job ${id}`}
            >
              Try again
            </Button>
          )}{" "}
          {canManage && canCancel(job) && (
            <Button
              size="sm"
              busy={busy === "cancel"}
              disabled={busy !== undefined}
              onClick={() => void act("cancel")}
              aria-label={`Cancel job ${id}`}
            >
              Cancel
            </Button>
          )}
        </div>
      </div>
      <p className="text-xs text-fg-muted">{timeline(job)}</p>
      {failure && job.state !== JobState.COMPLETED && (
        <p className="text-xs text-danger-fg break-words">Last error: {failure}</p>
      )}
      {error && <Notice tone="danger">{error}</Notice>}
      <details className="text-xs">
        <summary className="w-fit cursor-pointer rounded-sm text-fg-muted hover:text-fg focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-focus">
          Details
        </summary>
        <dl className="mt-2 flex flex-col gap-3">
          <Detail term="Input">
            <Code>{prettyJson(job.argsJson) || "None"}</Code>
          </Detail>
          {job.outputJson && (
            <Detail term="Output">
              <Code>{prettyJson(job.outputJson)}</Code>
            </Detail>
          )}
          <Detail term="Queue">{job.queue}</Detail>
          {job.errors.length > 0 && (
            <Detail term="Failed attempts">
              <ol className="flex flex-col gap-1">
                {job.errors.map((e) => (
                  <li key={`${e.attempt}-${formatTime(e.at)}`}>
                    <span className="text-fg-muted">
                      Attempt {e.attempt}, {formatTime(e.at)}:
                    </span>{" "}
                    <span className="break-words">{e.message}</span>
                  </li>
                ))}
              </ol>
            </Detail>
          )}
        </dl>
      </details>
    </li>
  );
}

/** When the job was made, ran or will run, in one line. */
function timeline(job: Job): string {
  const created = `Created ${formatTime(job.createdAt)}`;
  switch (job.state) {
    case JobState.RUNNING:
      return `${created} · started ${formatTime(job.attemptedAt)}`;
    case JobState.SCHEDULED:
    case JobState.RETRYABLE:
      return `${created} · next attempt ${formatTime(job.scheduledAt)}`;
    case JobState.COMPLETED:
    case JobState.CANCELLED:
    case JobState.DISCARDED:
      return `${created} · finished ${formatTime(job.finalizedAt)}`;
    default:
      return created;
  }
}

function StateBadge({ state }: { state: JobState }) {
  const { label, tone } = describeState(state);
  return <Badge tone={tone}>{label}</Badge>;
}

function Detail({ term, children }: { term: string; children: ReactNode }) {
  return (
    <div className="flex flex-col gap-1">
      <dt className="font-medium">{term}</dt>
      <dd>{children}</dd>
    </div>
  );
}

function Code({ children }: { children: string }) {
  return (
    <pre className="max-h-64 overflow-auto rounded-md border border-line bg-canvas p-2 font-mono text-xs whitespace-pre-wrap break-words">
      {children}
    </pre>
  );
}
