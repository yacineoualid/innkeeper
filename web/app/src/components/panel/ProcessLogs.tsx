// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { type Process, type ProcessRun, ProcessService } from "@innkeeper/api";
import { logTime } from "../../lib/processes.ts";
import { JournalLog } from "./JournalLog.tsx";

/** The end of a process's output, or of one run's of a scheduled job (ADR-0025). */
export function ProcessLogs({ process, run }: { process: Process; run?: ProcessRun }) {
  const { data, error, isFetching, refetch } = useQuery(
    ProcessService.method.readProcessLog,
    { id: process.id, lines: 200, runId: run?.id ?? "" },
    { staleTime: 0, refetchOnWindowFocus: false, retry: false },
  );
  return (
    <JournalLog
      what={run ? `the run of ${logTime(run.startedAt)}` : process.name}
      note="What it wrote on its standard output and error, with the server's notes on its starts and stops."
      data={data}
      error={error}
      busy={isFetching}
      onFetch={() => void refetch()}
    />
  );
}
