// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { FtpService } from "@innkeeper/api";
import { Notice, Rule, Skeleton, Switch } from "@innkeeper/ui";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { StepUpCancelled } from "../../lib/stepup.ts";
import { useStepUp } from "../StepUp.tsx";

/** Whether a server's projects can have FTP, always with encryption (ADR-0062). */
export function Ftp({ nodeId, canManage }: { nodeId: string; canManage: boolean }) {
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
  const many = accounts === 1 ? "There is 1 account" : `There are ${accounts || "no"} accounts`;
  return (
    <Rule
      name="FTP"
      holds={
        data ? (
          data.on ? (
            <>
              Programs connect to <span className="break-all">{data.host}</span>
            </>
          ) : (
            "It is off"
          )
        ) : error ? (
          "It does not say"
        ) : (
          <Skeleton className="h-6 w-56 max-w-full" />
        )
      }
      action={
        data && (
          <Switch
            label="Let projects have FTP accounts"
            hideLabel
            checked={data.on}
            disabled={!canManage || busy}
            onChange={(on) => void set(on)}
          />
        )
      }
    >
      {error && errorMessage(error)}
      {data && (
        <div className="flex flex-col gap-3">
          <p>
            For people who come with FTP programs, cameras and the like. It is always encrypted, and
            opens the ports 21, 990 and 30000 to 30099. SFTP needs none of this.
            {data.on
              ? ` ${many} on this server.`
              : accounts > 0 && ` ${many} on this server, and nobody can use them while it is off.`}
          </p>
          {failed && <Notice tone="danger">{failed}</Notice>}
          {data.applying && <p role="status">The server turns it on…</p>}
          {data.problem && <Notice tone="warning">{data.problem}</Notice>}
        </div>
      )}
    </Rule>
  );
}
