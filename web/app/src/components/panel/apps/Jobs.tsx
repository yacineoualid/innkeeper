// SPDX-License-Identifier: AGPL-3.0-only

import { timestampDate } from "@bufbuild/protobuf/wkt";
import { useQuery } from "@connectrpc/connect-query";
import { type Process, ProcessService } from "@innkeeper/api";
import { Button, Card, LastRuns } from "@innkeeper/ui";
import { logTime } from "../../../lib/processes.ts";
import { runsWent, scheduleWords, wentWrong } from "../../../lib/runs.ts";

/** Of how many jobs the runs are shown. Their server has to be asked for each. */
const most = 3;

/** How the jobs went lately. */
export function Jobs({ jobs, onOpen }: { jobs: Process[]; onOpen: (p: Process) => void }) {
  if (jobs.length === 0) return null;
  return (
    <Card title="Jobs">
      <ul aria-label="Jobs" className="flex flex-col gap-5 text-sm">
        {jobs.slice(0, most).map((p) => (
          <Job key={p.id} process={p} onOpen={() => onOpen(p)} />
        ))}
      </ul>
    </Card>
  );
}

function Job({ process: p, onOpen }: { process: Process; onOpen: () => void }) {
  const { data } = useQuery(
    ProcessService.method.listProcessRuns,
    { id: p.id },
    { staleTime: 30_000, retry: false, refetchOnWindowFocus: false },
  );
  const runs = data?.runs ?? [];
  const went = data && runsWent(runs);
  return (
    <li className="flex flex-col gap-2.5">
      {went && runs.length > 1 && (
        <LastRuns
          label={went}
          runs={[...runs].reverse().map((r) => ({
            name: logTime(r.startedAt),
            value:
              r.startedAt && r.endedAt
                ? timestampDate(r.endedAt).getTime() - timestampDate(r.startedAt).getTime()
                : 0,
            failed: wentWrong(r),
          }))}
        />
      )}
      <p className="text-fg-muted">
        <span className="font-semibold text-fg">{p.name}</span>:{" "}
        {scheduleWords(p.settings?.schedule ?? "", p.settings?.timeZone ?? "")}. {went}
      </p>
      <div>
        <Button onClick={onOpen} aria-label={`What it said: ${p.name}`}>
          What it said
        </Button>
      </div>
    </li>
  );
}
