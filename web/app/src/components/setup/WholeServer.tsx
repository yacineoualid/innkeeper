// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { type Account, HostingService } from "@innkeeper/api";
import { Button, Notice } from "@innkeeper/ui";
import { useState } from "react";
import { describeLimits } from "../../lib/hosting.ts";
import { ProjectLimits } from "../hosting/ProjectLimits.tsx";

/** Projects from the time as a personal server, which may take it from all others. */
export function WholeServer({ canManage }: { canManage: boolean }) {
  const { data, refetch } = useQuery(HostingService.method.listAccounts);
  const [changing, setChanging] = useState<string>();
  const memory = new Map(data?.servers.map((s) => [s.id, s.memoryBytes]));
  const whole = (a: Account) => {
    const all = memory.get(a.nodeId) ?? 0n;
    return !a.planId && all > 0n && (a.limits?.memoryBytes ?? 0n) >= all;
  };
  const projects = data?.accounts.filter(whole) ?? [];
  if (projects.length === 0) return null;
  return (
    <Notice
      tone="warning"
      title={
        projects.length === 1
          ? "One project may use the whole server"
          : `${projects.length} projects may use the whole server`
      }
    >
      <div className="flex flex-col gap-3">
        <p>
          Beside customers, that can make their projects slow.{" "}
          {canManage && "Give each a plan, or limits of its own."}
        </p>
        <ul aria-label="Projects that may use the whole server" className="flex flex-col gap-3">
          {projects.map((p) => (
            <li key={p.id} className="flex flex-col gap-2">
              <div className="flex flex-wrap items-center justify-between gap-3">
                <span>
                  <strong>{p.name}</strong> · {describeLimits(p.limits)}
                </span>
                {canManage && changing !== p.id && (
                  <Button
                    aria-label={`Limits of ${p.name}`}
                    onClick={() => setChanging(p.id)}
                    disabled={changing !== undefined}
                  >
                    Limits…
                  </Button>
                )}
              </div>
              {changing === p.id && (
                <div className="rounded-md bg-surface text-fg">
                  <ProjectLimits
                    account={p}
                    hasPlans
                    onDone={() => setChanging(undefined)}
                    onChange={refetch}
                  />
                </div>
              )}
            </li>
          ))}
        </ul>
      </div>
    </Notice>
  );
}
