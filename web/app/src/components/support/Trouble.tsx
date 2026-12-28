// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { BackupService, BackupState, HostingService, MonitorService } from "@innkeeper/api";
import { Notice } from "@innkeeper/ui";
import { formatTime } from "../../lib/format.ts";

/**
 * What is wrong with a project as far as Innkeeper sees it by itself. Whoever is about to ask for help
 * then knows that the host sees the same, and often need not ask (ADR-0054, decision 3).
 */
export function Trouble({ projectId }: { projectId: string }) {
  const options = { retry: false, enabled: projectId !== "" };
  const project = useQuery(
    HostingService.method.listAccounts,
    {},
    { retry: false },
  ).data?.accounts.find((a) => a.id === projectId);
  const alerts =
    useQuery(
      MonitorService.method.listAlerts,
      { accountId: projectId },
      options,
    ).data?.alerts.filter((a) => !a.endedAt) ?? [];
  const last = useQuery(
    BackupService.method.listBackups,
    { accountId: projectId },
    options,
  ).data?.backups.find((b) => b.endedAt);
  const all = [
    ...(project?.suspension
      ? [
          `The project is suspended since ${formatTime(project.suspension.at)}. Why, and what to do about it, is on its page.`,
        ]
      : []),
    ...alerts.map((a) => `${a.summary} Since ${formatTime(a.beganAt)}.`),
    ...(last?.state === BackupState.FAILED
      ? [`The last backup failed, on ${formatTime(last.endedAt)}.`]
      : []),
  ];
  if (all.length === 0) return null;
  return (
    <Notice tone="warning" title="Your host sees this, too">
      <ul className="flex flex-col gap-1">
        {all.map((text) => (
          <li key={text} className="break-words">
            {text}
          </li>
        ))}
      </ul>
    </Notice>
  );
}
