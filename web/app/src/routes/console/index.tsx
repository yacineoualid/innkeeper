// SPDX-License-Identifier: AGPL-3.0-only

import { timestampDate } from "@bufbuild/protobuf/wkt";
import { useQuery } from "@connectrpc/connect-query";
import { SystemService } from "@innkeeper/api";
import { Card, Notice } from "@innkeeper/ui";
import { createFileRoute, useNavigate } from "@tanstack/react-router";
import { useEffect } from "react";
import { AdviceCard } from "../../components/advice/AdviceList.tsx";
import { BackupHealth } from "../../components/backups/BackupHealth.tsx";
import { AlertsCard } from "../../components/monitor/Alerts.tsx";
import { Morning } from "../../components/needs/Morning.tsx";
import { ResellerOverview } from "../../components/resellers/ResellerOverview.tsx";
import { Checklist } from "../../components/setup/Checklist.tsx";
import { UpdateNotice } from "../../components/updates/Updates.tsx";
import { can, Permission, useCurrentUser } from "../../lib/session.ts";
import { useInstallation } from "../../lib/setup.ts";
import { useSide } from "../../lib/side.tsx";

export const Route = createFileRoute("/console/")({ component: Overview });

function Overview() {
  const { resellerId } = useSide();
  return resellerId === "" ? <HostOverview /> : <ResellerOverview />;
}

function HostOverview() {
  const me = useCurrentUser().data;
  const installation = useInstallation().data;
  const navigate = useNavigate();
  const settingUp = installation !== undefined && !installation.setupFinished;
  const canSetUp = can(me, Permission.SettingsManage);

  // Until setup is finished, those who can finish it land on the wizard.
  useEffect(() => {
    if (settingUp && canSetUp) void navigate({ to: "/console/setup", replace: true });
  }, [settingUp, canSetUp, navigate]);

  if (settingUp && canSetUp) return null;
  return (
    <div className="flex flex-col gap-6">
      <Morning />
      {settingUp && (
        <Notice tone="info">
          Setup is not finished yet. An owner or a system administrator needs to finish it.
        </Notice>
      )}
      {can(me, Permission.NodesRead) && <UpdateNotice />}
      <div className="grid gap-4 lg:grid-cols-2">
        <Card title="Get started">
          <Checklist me={me} host={window.location.hostname} />
        </Card>
        {can(me, Permission.HostingRead) && <AlertsCard />}
        {can(me, Permission.NodesRead) && <AdviceCard />}
        {can(me, Permission.ProjectsRead) && <BackupHealth me={me} />}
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
