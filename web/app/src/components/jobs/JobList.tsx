// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useInfiniteQuery, useTransport } from "@connectrpc/connect-query";
import { type Job, JobService, JobState } from "@innkeeper/api";
import { RefreshCw } from "lucide-react";
import { type ReactNode, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";
import {
  canCancel,
  describeJob,
  describeState,
  filterStates,
  jobFilters,
  lastError,
  offersRetry,
  prettyJson,
  type Tone,
} from "../../lib/jobs.ts";
import { Card } from "../AreaShell.tsx";
import { Button, Notice, SelectField } from "../Form.tsx";

const pageSize = 50;

/** The control plane's background jobs, newest first, with retry and cancel for managers. */
export function JobList({ canManage }: { canManage: boolean }) {
  const [filter, setFilter] = useState<string>("all");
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
    <Card title="Recent jobs">
      <div className="flex flex-col gap-4">
        <div className="flex flex-wrap items-end gap-3">
          <div className="w-48">
            <SelectField label="Show" value={filter} onChange={(e) => setFilter(e.target.value)}>
              {jobFilters.map((f) => (
                <option key={f.id} value={f.id}>
                  {f.label}
                </option>
              ))}
            </SelectField>
          </div>
          <Button busy={isRefetching} onClick={() => void refetch()}>
            {!isRefetching && <RefreshCw aria-hidden size={14} />}
            Refresh
          </Button>
        </div>
        {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
        {isPending && <p className="text-fg-muted">Loading…</p>}
        {data && jobs.length === 0 && <p className="text-fg-muted">No jobs to show.</p>}
        {jobs.length > 0 && (
          <ul aria-label="Jobs" className="divide-y divide-line">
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
              Load older jobs
            </Button>
          </div>
        )}
      </div>
    </Card>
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
          <p className="font-medium break-words">{describeJob(job)}</p>
          <p className="font-mono text-xs text-fg-muted">
            {job.kind} #{id}
          </p>
        </div>
        <div className="flex flex-wrap items-center gap-3">
          <StateBadge state={job.state} />
          <span className="text-xs text-fg-muted">
            Attempt {job.attempt} of {job.maxAttempts}
          </span>
          {canManage && offersRetry(job) && (
            <Button
              busy={busy === "retry"}
              disabled={busy !== undefined}
              onClick={() => void act("retry")}
              aria-label={`Retry job ${id}`}
            >
              Retry
            </Button>
          )}
          {canManage && canCancel(job) && (
            <Button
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

const badgeStyles: Record<Tone, string> = {
  neutral: "border-line-strong bg-canvas text-fg-muted",
  info: "border-info bg-info-soft text-info-fg",
  success: "border-success bg-success-soft text-success-fg",
  warning: "border-warning bg-warning-soft text-warning-fg",
  danger: "border-danger bg-danger-soft text-danger-fg",
};

function StateBadge({ state }: { state: JobState }) {
  const { label, tone } = describeState(state);
  return (
    <span className={`rounded-full border px-2 py-0.5 text-xs font-medium ${badgeStyles[tone]}`}>
      {label}
    </span>
  );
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
