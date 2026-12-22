// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { type ComposeService, type ContainerApp, ContainerAppService } from "@innkeeper/api";
import { Badge, Button } from "@innkeeper/ui";
import { useState } from "react";
import { describeServiceState } from "../../lib/containers.ts";
import { sentence } from "../../lib/format.ts";
import { ServiceDetails, ServiceName } from "./ContainerServices.tsx";
import { JournalLog } from "./JournalLog.tsx";
import { LastOutput } from "./LastOutput.tsx";

/** A saved app's services: how each does, its log, and Restart. */
export function RunningServices({
  app,
  output,
  outputOf,
  onRestart,
  busy,
}: {
  app: ContainerApp;
  /** The last output of the service outputOf, which stopped. */
  output: string[];
  outputOf: string | undefined;
  /** Not given to those who may not restart one. */
  onRestart?: (service: string) => void;
  busy: boolean;
}) {
  return (
    <ul aria-label={`Services of ${app.name}`} className="flex flex-col gap-2">
      {app.services.map((s) => (
        <ServiceItem
          key={s.name}
          app={app}
          service={s}
          output={s.name === outputOf ? output : []}
          onRestart={onRestart && (() => onRestart(s.name))}
          busy={busy}
        />
      ))}
    </ul>
  );
}

function ServiceItem({
  app,
  service: s,
  output,
  onRestart,
  busy,
}: {
  app: ContainerApp;
  service: ComposeService;
  output: string[];
  onRestart?: () => void;
  busy: boolean;
}) {
  const [showLogs, setShowLogs] = useState(false);
  const state = describeServiceState(s.state);
  return (
    <li className="flex flex-col gap-2 rounded-lg border border-line p-3 text-sm">
      <div className="flex flex-wrap items-center justify-between gap-x-3 gap-y-2">
        <div className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1">
          <ServiceName service={s} />
          {state && <Badge tone={state.tone}>{state.label}</Badge>}
        </div>
        <div className="flex flex-wrap gap-2">
          <Button
            onClick={() => setShowLogs((v) => !v)}
            aria-expanded={showLogs}
            aria-label={`Logs of ${s.name} in ${app.name}`}
          >
            Logs
          </Button>
          {onRestart && (
            <Button
              onClick={onRestart}
              disabled={busy}
              aria-label={`Restart ${s.name} in ${app.name}`}
            >
              Restart
            </Button>
          )}
        </div>
      </div>
      {s.message && <p className="text-fg-muted">{sentence(s.message)}</p>}
      {showLogs && <ServiceLogs app={app} service={s.name} />}
      <LastOutput lines={output} />
      <ServiceDetails app={app.name} service={s} />
    </li>
  );
}

function ServiceLogs({ app, service }: { app: ContainerApp; service: string }) {
  const { data, error, isFetching, refetch } = useQuery(
    ContainerAppService.method.readContainerLog,
    { id: app.id, service, lines: 200 },
    { staleTime: 0, refetchOnWindowFocus: false, retry: false },
  );
  return (
    <JournalLog
      what={`${service} in ${app.name}`}
      note="What its container wrote, with the server's notes on its starts and stops."
      data={data}
      error={error}
      busy={isFetching}
      onFetch={() => void refetch()}
    />
  );
}
