// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { FileCheckService } from "@innkeeper/api";
import { Card, Notice, Skeleton, Switch } from "@innkeeper/ui";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";

/** Whether ClamAV looks at the files of a server's projects, too (ADR-0041). */
export function VirusScannerCard({ nodeId, canManage }: { nodeId: string; canManage: boolean }) {
  const transport = useTransport();
  const { data, error, refetch } = useQuery(
    FileCheckService.method.getVirusScanner,
    { nodeId },
    { refetchInterval: (q) => (q.state.data?.applying ? 3_000 : false) },
  );
  const [busy, setBusy] = useState(false);
  const [failed, setFailed] = useState<string>();

  async function set(on: boolean) {
    setBusy(true);
    setFailed(undefined);
    try {
      await createClient(FileCheckService, transport).setVirusScanner({ nodeId, on });
      await refetch();
    } catch (e) {
      setFailed(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Card title="Viruses">
      <div className="flex flex-col gap-3">
        {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
        {!data && !error && <Skeleton className="h-16" />}
        {data && (
          <>
            <Switch
              label="Have ClamAV look at the projects’ files, too"
              hint={
                data.possible
                  ? "It finds programs for Windows that somebody put into a site for others to download. It needs a gigabyte of memory while it looks, at night. Harmful files in sites are found without it."
                  : "It needs a gigabyte of memory for its signatures, and is there for servers with 4 GB and more. Harmful files in sites are found without it."
              }
              checked={data.on}
              disabled={!canManage || busy || (!data.on && !data.possible)}
              onChange={(on) => void set(on)}
            />
            {failed && <Notice tone="danger">{failed}</Notice>}
            {data.applying && <p role="status">The server gets ClamAV and its signatures…</p>}
            {data.problem && <Notice tone="warning">{data.problem}</Notice>}
            {data.signaturesAt && (
              <p className="text-sm text-fg-muted">
                Its signatures are from {formatTime(data.signaturesAt)}.
              </p>
            )}
          </>
        )}
      </div>
    </Card>
  );
}
