// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { type Process, type ProcessRun, ProcessService } from "@innkeeper/api";
import { Button, Notice } from "@innkeeper/ui";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";
import { logTime } from "../../lib/processes.ts";

/**
 * The end of a process's output, or of one run's of a scheduled job, which
 * its server's journal keeps, read when asked (ADR-0022, ADR-0025): the
 * latest lines, and a button to fetch them again.
 */
export function ProcessLogs({ process, run }: { process: Process; run?: ProcessRun }) {
  const what = run ? `the run of ${logTime(run.startedAt)}` : process.name;
  const { data, error, isFetching, refetch } = useQuery(
    ProcessService.method.readProcessLog,
    { id: process.id, lines: 200, runId: run?.id ?? "" },
    { staleTime: 0, refetchOnWindowFocus: false, retry: false },
  );
  return (
    <section
      aria-label={`Logs of ${what}`}
      className="flex flex-col gap-3 rounded-lg border border-line p-4"
    >
      <div className="flex flex-wrap items-center justify-between gap-3">
        <p className="text-sm text-fg-muted">
          What it wrote on its standard output and error, with the server's notes on its starts and
          stops.
        </p>
        <Button busy={isFetching} onClick={() => void refetch()}>
          Fetch again
        </Button>
      </div>
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {data && data.lines.length === 0 && <p className="text-sm text-fg-muted">No output yet.</p>}
      {data && data.lines.length > 0 && (
        <section
          aria-label={`Output of ${what}`}
          // The log scrolls, so it takes focus to scroll by keyboard.
          // biome-ignore lint/a11y/noNoninteractiveTabindex: a scrolling region must be focusable.
          tabIndex={0}
          className="max-h-96 overflow-auto rounded-md bg-canvas p-3 focus-visible:outline-2 focus-visible:outline-focus"
        >
          <pre className="font-mono text-xs whitespace-pre-wrap break-all">
            {data.lines.map((l) => `${logTime(l.time)}  ${l.text}`).join("\n")}
          </pre>
        </section>
      )}
      {data && (
        <p className="text-xs text-fg-muted">
          {data.truncated ? `The latest ${data.lines.length} lines` : "Every line"}, read{" "}
          {formatTime(data.readAt)}. The server's journal keeps them as long as its size allows.
        </p>
      )}
    </section>
  );
}
