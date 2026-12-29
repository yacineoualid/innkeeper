// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { FtpService } from "@innkeeper/api";
import { Card, Notice, Skeleton, Switch } from "@innkeeper/ui";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { StepUpCancelled } from "../../lib/stepup.ts";
import { useStepUp } from "../StepUp.tsx";

/** Whether a server's projects can have FTP, always with encryption (ADR-0062). */
export function FtpCard({ nodeId, canManage }: { nodeId: string; canManage: boolean }) {
  const transport = useTransport();
  const stepUp = useStepUp();
  const { data, error, refetch } = useQuery(
    FtpService.method.getFtpServer,
    { nodeId },
    { refetchInterval: (q) => (q.state.data?.applying || q.state.data?.problem ? 5_000 : false) },
  );
  const [busy, setBusy] = useState(false);
  const [failed, setFailed] = useState<string>();

  async function set(on: boolean) {
    setBusy(true);
    setFailed(undefined);
    try {
      await stepUp(() => createClient(FtpService, transport).setFtpServer({ nodeId, on }));
      await refetch();
    } catch (e) {
      if (!(e instanceof StepUpCancelled)) setFailed(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  const accounts = data?.accounts ?? 0;
  return (
    <Card title="FTP">
      <div className="flex flex-col gap-3">
        {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
        {!data && !error && <Skeleton className="h-16" />}
        {data && (
          <>
            <Switch
              label="Let projects have FTP accounts"
              hint="For people who come with FTP programs, cameras and the like. It is always encrypted. While it is on, the ports 21, 990 and 30000 to 30099 are open. SFTP needs none of this."
              checked={data.on}
              disabled={!canManage || busy}
              onChange={(on) => void set(on)}
            />
            {failed && <Notice tone="danger">{failed}</Notice>}
            {data.applying && <p role="status">The server turns it on…</p>}
            {data.problem && <Notice tone="warning">{data.problem}</Notice>}
            {(data.on || accounts > 0) && (
              <p className="text-sm text-fg-muted">
                {accounts === 1 ? "There is 1 account" : `There are ${accounts || "no"} accounts`}{" "}
                on this server
                {data.on ? (
                  <>
                    . Programs connect to <span className="font-mono break-all">{data.host}</span>.
                  </>
                ) : (
                  ", and nobody can use them while it is off."
                )}
              </p>
            )}
          </>
        )}
      </div>
    </Card>
  );
}
