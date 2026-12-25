// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { type Account, AccountState, HostingService } from "@innkeeper/api";
import { Badge, Button, Card, Notice, SelectField } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { RefreshCw } from "lucide-react";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";
import {
  byDiskSpace,
  canChange,
  describeDisk,
  describeFiles,
  describeLimits,
  describeState,
  hasProblem,
  isDiskLimitIdle,
  refreshInterval,
  stateDetail,
} from "../../lib/hosting.ts";
import { limitInfo, limitName } from "../../lib/plans.ts";
import { useHasPlans } from "../plans/PlanChoice.tsx";
import { ProjectLimits } from "./ProjectLimits.tsx";
import { KeepAccount, RemoveAccount } from "./RemoveAccount.tsx";

/** The hosting accounts, with changes and removal for managers. */
export function AccountList({ canManage }: { canManage: boolean }) {
  const { data, error, isPending, isRefetching, refetch } = useQuery(
    HostingService.method.listAccounts,
    {},
    { refetchInterval: (query) => refreshInterval(query.state.data?.accounts ?? []) },
  );
  const [order, setOrder] = useState<"name" | "disk" | "limits">("name");
  const all = data?.accounts ?? [];
  const measured = all.some((a) => a.disk);
  const atLimits = all.some((a) => a.reached.length > 0);
  const accounts =
    order === "disk" && measured
      ? byDiskSpace(all)
      : order === "limits" && atLimits
        ? all.toSorted((a, b) => b.reached.length - a.reached.length)
        : all;

  return (
    <Card title="Accounts">
      <div className="flex flex-col gap-4">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <p className="text-fg-muted">
            {accounts.length > 0 &&
              `${accounts.length} ${accounts.length === 1 ? "account" : "accounts"}`}
          </p>
          <div className="flex flex-wrap items-end gap-3">
            {(measured || atLimits) && all.length > 1 && (
              <SelectField
                label="Sort by"
                value={order}
                onChange={(e) => {
                  const v = e.target.value;
                  setOrder(v === "disk" || v === "limits" ? v : "name");
                }}
              >
                <option value="name">Name</option>
                {measured && <option value="disk">Disk space, most first</option>}
                {atLimits && <option value="limits">At their limits first</option>}
              </SelectField>
            )}
            <Button busy={isRefetching} onClick={() => void refetch()}>
              {!isRefetching && <RefreshCw aria-hidden size={14} />}
              Refresh
            </Button>
          </div>
        </div>
        {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
        {isPending && <p className="text-fg-muted">Loading…</p>}
        {data && accounts.length === 0 && (
          <p className="text-fg-muted">
            No hosting accounts yet.{canManage && " Create one below."}
          </p>
        )}
        {accounts.length > 0 && (
          <ul aria-label="Hosting accounts" className="divide-y divide-line">
            {accounts.map((a) => (
              <AccountItem
                key={a.id}
                account={a}
                backedUp={data?.backedUp ?? false}
                canManage={canManage}
                onChange={refetch}
              />
            ))}
          </ul>
        )}
      </div>
    </Card>
  );
}

function AccountItem({
  account,
  backedUp,
  canManage,
  onChange,
}: {
  account: Account;
  backedUp: boolean;
  canManage: boolean;
  onChange: () => Promise<unknown>;
}) {
  const [mode, setMode] = useState<"view" | "edit" | "remove">("view");
  const hasPlans = useHasPlans();
  const { label, tone } = describeState(account.state);
  const detail = stateDetail(account);
  const serverGone = account.state === AccountState.SERVER_REMOVED;
  const leaving = account.state === AccountState.LAST_BACKUP;

  return (
    <li className="flex flex-col gap-2 py-3">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="min-w-0">
          <p className="font-medium break-words">{account.name}</p>
          <p className="text-xs text-fg-muted">
            {account.customerName && `${account.customerName} · `}
            UID {account.uid} · {account.nodeName || "No server"} · {account.home}
          </p>
        </div>
        <div className="flex flex-wrap items-center gap-3">
          <Badge tone={tone}>{label}</Badge>
          {canManage && canChange(account) && mode === "view" && (
            <>
              {leaving && <KeepAccount account={account} />}
              {!serverGone && !leaving && (
                <Button
                  onClick={() => setMode("edit")}
                  aria-label={`Change the limits of ${account.name}`}
                >
                  Change limits
                </Button>
              )}
              <Button
                onClick={() => setMode("remove")}
                aria-label={leaving ? `Remove ${account.name} now` : `Remove ${account.name}`}
              >
                {leaving ? "Remove now" : "Remove"}
              </Button>
            </>
          )}
        </div>
      </div>
      <p className="text-sm">
        {account.planName && `Plan ${account.planName}: `}
        {describeLimits(account.limits)}
      </p>
      {account.reached.length > 0 && (
        <p className="text-sm">
          <Badge tone="warning">At its limits</Badge> In the last day:{" "}
          {account.reached
            .map((k) => limitInfo(k))
            .filter((i) => i !== undefined)
            .map((i) => limitName(i))
            .join(", ")}
          .{" "}
          <Link
            to="/panel/projects/$projectId/{-$section}"
            params={{ projectId: account.id }}
            className="underline underline-offset-4"
          >
            See what happened
          </Link>
        </p>
      )}
      <DiskSpace account={account} />
      <p className="text-xs text-fg-muted">{timeline(account)}</p>
      {detail &&
        (hasProblem(account) ? (
          <Notice tone={account.state === AccountState.FAILED ? "danger" : "warning"}>
            {detail}
          </Notice>
        ) : (
          <p className="text-xs text-fg-muted">{detail}</p>
        ))}
      {mode === "edit" && (
        <ProjectLimits
          account={account}
          hasPlans={hasPlans || account.planId !== ""}
          onDone={() => setMode("view")}
          onChange={onChange}
        />
      )}
      {account.removalProblem && account.state !== AccountState.LAST_BACKUP && (
        <Notice tone="warning">
          {account.name} was not removed. {account.removalProblem} Try again, or remove it without a
          last backup.
        </Notice>
      )}
      {mode === "remove" && (
        <RemoveAccount account={account} backedUp={backedUp} onDone={() => setMode("view")} />
      )}
    </li>
  );
}

/** What an account has on the disk, and whether its limit holds. */
function DiskSpace({ account }: { account: Account }) {
  const files = describeFiles(account);
  return (
    <p className="text-sm">
      Disk space: {describeDisk(account)}
      {files && `, and ${files}`}
      {isDiskLimitIdle(account) && (
        <>
          . It does not hold yet:{" "}
          <Link
            to="/console/servers/$serverId"
            params={{ serverId: account.nodeId }}
            className="underline underline-offset-4"
          >
            turn on the disk limits of {account.nodeName || "the server"}
          </Link>
        </>
      )}
    </p>
  );
}

/** When the account was created and last changed, in one line. */
function timeline(account: Account): string {
  const parts = [`Created ${formatTime(account.createdAt)}`];
  const created = account.createdAt;
  const updated = account.updatedAt;
  if (
    updated &&
    created &&
    (updated.seconds !== created.seconds || updated.nanos !== created.nanos)
  ) {
    parts.push(`Changed ${formatTime(updated)}`);
  }
  return parts.join(" · ");
}
