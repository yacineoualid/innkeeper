// SPDX-License-Identifier: AGPL-3.0-only

import { timestampDate } from "@bufbuild/protobuf/wkt";
import { useQuery } from "@connectrpc/connect-query";
import { SystemService } from "@innkeeper/api";
import { createFileRoute } from "@tanstack/react-router";
import { Card } from "../../components/AreaShell.tsx";
import { Notice } from "../../components/Form.tsx";
import { useCurrentUser } from "../../lib/session.ts";

export const Route = createFileRoute("/console/")({ component: Overview });

function Overview() {
  const me = useCurrentUser().data;
  return (
    <div className="flex flex-col gap-6">
      <h1 className="text-2xl font-semibold">Overview</h1>
      {me && !me.role && (
        <Notice tone="warning">
          You have no role in this installation, so you can only manage your own account. Ask an
          owner to invite you again.
        </Notice>
      )}
      <div className="grid gap-4 lg:grid-cols-2">
        <Card title="Get started">
          <p className="text-fg-muted">
            Add a web server on the Servers page, then create hosting accounts on it: each is a
            Linux user with limits on CPU, memory and processes. Sites and apps arrive in milestone
            P1.
          </p>
        </Card>
        <Card title="Control plane">
          <VersionDetails />
        </Card>
      </div>
    </div>
  );
}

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
