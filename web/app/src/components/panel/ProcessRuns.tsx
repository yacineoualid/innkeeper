// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { type Process, type ProcessRun, ProcessRunState, ProcessService } from "@innkeeper/api";
import { Badge, Button, Notice } from "@innkeeper/ui";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";
import { describeRun, logTime } from "../../lib/processes.ts";
import { ProcessLogs } from "./ProcessLogs.tsx";

/**
 * A scheduled job's last 20 runs, with each one's output (ADR-0025, decision
 * 8). They are read from its server when asked, and again every few seconds
 * while one goes on.
 */
export function ProcessRuns({ process }: { process: Process }) {
  const { data, error, isFetching, refetch } = useQuery(
    ProcessService.method.listProcessRuns,
    { id: process.id },
    {
      // Each opening, and each run by hand, reads them again.
      staleTime: 0,
      refetchOnWindowFocus: false,
      retry: false,
      refetchInterval: (query) =>
        query.state.data?.runs.some((r) => r.state === ProcessRunState.RUNNING) ? 3_000 : false,
    },
  );
  return (
    <section
      aria-label={`Runs of ${process.name}`}
      className="flex flex-col gap-3 rounded-lg border border-line p-4"
    >
      <div className="flex flex-wrap items-center justify-between gap-3">
        <p className="text-sm text-fg-muted">
          Its last 20 runs, on its schedule and by hand, newest first.
        </p>
        <Button busy={isFetching} onClick={() => void refetch()}>
          Fetch again
        </Button>
      </div>
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {data && data.runs.length === 0 && <p className="text-sm text-fg-muted">No runs yet.</p>}
      {data && data.runs.length > 0 && (
        <ul aria-label={`Last runs of ${process.name}`} className="divide-y divide-line">
          {data.runs.map((run) => (
            <RunItem key={run.id} process={process} run={run} />
          ))}
        </ul>
      )}
      {data && (
        <p className="text-xs text-fg-muted">
          Read {formatTime(data.readAt)}. The server's journal keeps them as long as its size
          allows.
        </p>
      )}
    </section>
  );
}

function RunItem({ process, run }: { process: Process; run: ProcessRun }) {
  const [showOutput, setShowOutput] = useState(false);
  const { label, tone, detail } = describeRun(run);
  const started = logTime(run.startedAt);
  return (
    <li className="flex flex-col gap-2 py-2">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex flex-wrap items-center gap-2 text-sm">
          <span className="tabular-nums">{started}</span>
          <Badge tone={tone}>{label}</Badge>
          {detail && <span className="text-fg-muted">{detail}</span>}
        </div>
        <Button
          onClick={() => setShowOutput((v) => !v)}
          aria-expanded={showOutput}
          aria-label={`Output of the run of ${started}`}
        >
          Output
        </Button>
      </div>
      {showOutput && <ProcessLogs process={process} run={run} />}
    </li>
  );
}
