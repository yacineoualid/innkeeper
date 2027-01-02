// SPDX-License-Identifier: AGPL-3.0-only

import { timestampDate } from "@bufbuild/protobuf/wkt";
import { useQuery } from "@connectrpc/connect-query";
import { SystemService } from "@innkeeper/api";
import { Card, Notice } from "@innkeeper/ui";
import { createFileRoute } from "@tanstack/react-router";
import { Updates } from "../../components/updates/Updates.tsx";
import { can, Permission, useCurrentUser } from "../../lib/session.ts";

export const Route = createFileRoute("/console/updates")({ component: UpdatesPage });

function UpdatesPage() {
  const me = useCurrentUser().data;
  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-col gap-1">
        <h1 className="text-2xl font-semibold">Updates</h1>
        <p className="text-fg-muted">Newer versions of Innkeeper, and what they change.</p>
      </div>
      {can(me, Permission.NodesRead) ? (
        <Updates canManage={can(me, Permission.NodesManage)} />
      ) : (
        <Notice tone="warning">Your role does not include servers.</Notice>
      )}
      <Card title="Control plane">
        <VersionDetails />
      </Card>
    </div>
  );
}

/** What runs here, to the letter. */
function VersionDetails() {
  const { data, error, isPending } = useQuery(SystemService.method.getVersion);
  if (error) {
    return (
      <p className="text-danger-fg">
        The control plane did not answer: {error.message}. Check that innkeeper-core is running.
      </p>
    );
  }
  if (isPending) return <p className="text-fg-muted">Loading…</p>;

  const rows: [string, string][] = [
    ["Version", data.version],
    ["Commit", data.commit ? data.commit.slice(0, 12) : "unknown"],
    ["Built", data.buildTime ? timestampDate(data.buildTime).toLocaleString() : "unknown"],
    ["Go", data.goVersion],
    ["Platform", data.platform],
  ];
  return (
    <dl className="grid grid-cols-[max-content_1fr] gap-x-6 gap-y-1.5">
      {rows.map(([term, value]) => (
        <div key={term} className="contents">
          <dt className="text-fg-muted">{term}</dt>
          <dd className="font-mono">{value}</dd>
        </div>
      ))}
    </dl>
  );
}
