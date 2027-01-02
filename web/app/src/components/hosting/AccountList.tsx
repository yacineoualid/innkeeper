// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { type Account, AccountState, HostingService, PlanService } from "@innkeeper/api";
import { Badge, Button, Card, Checkbox, Field, Notice, SelectField } from "@innkeeper/ui";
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
  isShown,
  refreshInterval,
  type Shown,
  stateDetail,
} from "../../lib/hosting.ts";
import { limitInfo, limitName } from "../../lib/plans.ts";
import { useSide } from "../../lib/side.tsx";
import { useHasPlans } from "../plans/PlanChoice.tsx";
import { GiveAccounts } from "./GiveAccounts.tsx";
import { ProjectLimits } from "./ProjectLimits.tsx";
import { KeepAccount, RemoveAccount } from "./RemoveAccount.tsx";
import {
  PlanAccounts,
  ResumeAccounts,
  SuspendAccounts,
  Suspended,
  suspendedBy,
} from "./Suspend.tsx";

/** The hosting accounts, with changes and removal for managers. */
export function AccountList({ canManage }: { canManage: boolean }) {
  const side = useSide();
  const words = side.staff
    ? { one: "account", many: "accounts" }
    : { one: "project", many: "projects" };
  const { data, error, isPending, isRefetching, refetch } = useQuery(
    HostingService.method.listAccounts,
    { resellerId: side.resellerId },
    { refetchInterval: (query) => refreshInterval(query.state.data?.accounts ?? []) },
  );
  const [order, setOrder] = useState<"name" | "disk" | "limits">("name");
  const [search, setSearch] = useState("");
  const [shown, setShown] = useState<Shown>("all");
  const [chosen, setChosen] = useState<ReadonlySet<string>>(new Set());
  const all = data?.accounts ?? [];
  const measured = all.some((a) => a.disk);
  const atLimits = all.some((a) => a.reached.length > 0);
  const found = all.filter((a) => isShown(a, shown, search));
  const accounts =
    order === "disk" && measured
      ? byDiskSpace(found)
      : order === "limits" && atLimits
        ? found.toSorted((a, b) => b.reached.length - a.reached.length)
        : found;
  const several = all.length > 1;

  return (
    <Card title={side.staff ? "Accounts" : "Projects"}>
      <div className="flex flex-col gap-4">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <p className="text-fg-muted">
            {all.length > 0 &&
              `${found.length < all.length ? `${found.length} of ` : ""}${all.length} ${all.length === 1 ? words.one : words.many}`}
          </p>
          <div className="flex flex-wrap items-end gap-3">
            {several && (
              <>
                <Field
                  label="Search"
                  type="search"
                  placeholder="Name, customer or plan"
                  value={search}
                  onChange={(e) => setSearch(e.target.value)}
                />
                <SelectField
                  label="Show"
                  value={shown}
                  onChange={(e) => setShown(e.target.value as Shown)}
                >
                  <option value="all">All</option>
                  <option value="suspended">Suspended</option>
                  <option value="limits">At their limits</option>
                  <option value="problems">Not in order</option>
                </SelectField>
              </>
            )}
            {(measured || atLimits) && several && (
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
        {data && all.length === 0 && (
          <p className="text-fg-muted">
            {side.staff ? "No hosting accounts yet." : "Your customers have no projects yet."}
            {canManage && (side.staff ? " Create one below." : " Make one on a customer’s page.")}
          </p>
        )}
        {all.length > 0 && accounts.length === 0 && (
          <p className="text-fg-muted">None of the {words.many} is like that.</p>
        )}
        {canManage && several && accounts.length > 0 && (
          <Several shown={accounts} chosen={chosen} onChoose={setChosen} />
        )}
        {accounts.length > 0 && (
          <ul
            aria-label={side.staff ? "Hosting accounts" : "Projects"}
            className="divide-y divide-line"
          >
            {accounts.map((a) => (
              <AccountItem
                key={a.id}
                account={a}
                backedUp={data?.backedUp ?? false}
                canManage={canManage}
                onChange={refetch}
                chosen={several && canManage ? chosen.has(a.id) : undefined}
                onChoose={(yes) =>
                  setChosen((now) => {
                    const next = new Set(now);
                    if (yes) next.add(a.id);
                    else next.delete(a.id);
                    return next;
                  })
                }
              />
            ))}
          </ul>
        )}
      </div>
    </Card>
  );
}

/** Does something to all accounts that are chosen among those shown (ADR-0044, decision 9). */
function Several({
  shown,
  chosen,
  onChoose,
}: {
  shown: Account[];
  chosen: ReadonlySet<string>;
  onChoose: (ids: ReadonlySet<string>) => void;
}) {
  const [what, setWhat] = useState<"suspend" | "resume" | "plan" | "give">();
  const hasPlans = useHasPlans();
  const side = useSide();
  // One that a search hides is not changed unseen.
  const accounts = shown.filter((a) => chosen.has(a.id) && canChange(a));
  // Plans are those of whoever looks after the customers: not of several at once.
  const whose = new Set(accounts.map((a) => side.resellerId || a.resellerId));
  const [resellerId = ""] = whose;
  const plans =
    useQuery(
      PlanService.method.listPlans,
      { resellerId },
      { enabled: hasPlans && whose.size === 1 },
    ).data?.plans ?? [];
  const suspended = accounts.filter((a) => suspendedBy(a, side));
  const running = accounts.filter((a) => !suspendedBy(a, side));
  const done = () => {
    setWhat(undefined);
    onChoose(new Set());
  };
  return (
    <fieldset className="flex flex-col gap-3 rounded-md border border-line p-3">
      <legend className="sr-only">Several accounts at once</legend>
      <div className="flex flex-wrap items-center gap-3">
        <Checkbox
          label={accounts.length > 0 ? `${accounts.length} chosen` : "Choose all"}
          aria-label="Choose all that are shown"
          checked={accounts.length === shown.length}
          onChange={(e) => {
            setWhat(undefined);
            onChoose(new Set(e.target.checked ? shown.map((a) => a.id) : []));
          }}
        />
        {accounts.length > 0 && !what && (
          <>
            {running.length > 0 && (
              <Button onClick={() => setWhat("suspend")}>Suspend {running.length}…</Button>
            )}
            {suspended.length > 0 && (
              <Button onClick={() => setWhat("resume")}>Let {suspended.length} go on…</Button>
            )}
            {plans.length > 0 && whose.size === 1 && (
              <Button onClick={() => setWhat("plan")}>Give a plan…</Button>
            )}
            {hasPlans && <Button onClick={() => setWhat("give")}>Give to a customer…</Button>}
          </>
        )}
      </div>
      {what === "suspend" && running.length > 0 && (
        <SuspendAccounts accounts={running} onDone={done} />
      )}
      {what === "resume" && suspended.length > 0 && (
        <ResumeAccounts accounts={suspended} onDone={done} />
      )}
      {what === "plan" && accounts.length > 0 && (
        <PlanAccounts accounts={accounts} plans={plans} onDone={done} />
      )}
      {what === "give" && accounts.length > 0 && <GiveAccounts accounts={accounts} onDone={done} />}
    </fieldset>
  );
}

function AccountItem({
  account,
  backedUp,
  canManage,
  onChange,
  chosen,
  onChoose,
}: {
  account: Account;
  backedUp: boolean;
  canManage: boolean;
  onChange: () => Promise<unknown>;
  /** Undefined where nobody can choose. */
  chosen: boolean | undefined;
  onChoose: (chosen: boolean) => void;
}) {
  const side = useSide();
  const stopped = suspendedBy(account, side);
  const [mode, setMode] = useState<"view" | "edit" | "remove" | "suspend" | "resume">("view");
  const hasPlans = useHasPlans();
  const { label, tone } = describeState(account.state);
  const detail = stateDetail(account);
  const serverGone = account.state === AccountState.SERVER_REMOVED;
  const leaving = account.state === AccountState.LAST_BACKUP;

  return (
    <li className="flex flex-col gap-2 py-3">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="flex min-w-0 items-start gap-3">
          {chosen !== undefined && (
            <input
              type="checkbox"
              aria-label={`Choose ${account.name}`}
              checked={chosen}
              onChange={(e) => onChoose(e.target.checked)}
              className="mt-1 size-4 shrink-0 accent-primary focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-focus"
            />
          )}
          <div className="min-w-0">
            <p className="font-medium break-words">
              {side.staff ? (
                account.name
              ) : (
                <Link
                  to="/panel/projects/$projectId/{-$section}/{-$item}/{-$part}"
                  params={{ projectId: account.id }}
                  className="underline-offset-4 hover:underline"
                >
                  {account.name}
                </Link>
              )}
            </p>
            <p className="text-xs text-fg-muted">
              {account.customerName}
              {account.resellerName && `, of ${account.resellerName}`}
              {side.staff && (
                <>
                  {account.customerName && " · "}
                  {account.soldIn && `Sold in ${account.soldIn} · `}
                  UID {account.uid} · {account.nodeName || "No server"} · {account.home}
                </>
              )}
            </p>
          </div>
        </div>
        <div className="flex flex-wrap items-center gap-3">
          <Badge tone={tone}>{label}</Badge>
          {canManage && canChange(account) && mode === "view" && (
            <>
              {leaving && <KeepAccount account={account} />}
              {!serverGone && !leaving && (
                <Button
                  onClick={() => setMode("edit")}
                  aria-label={`Change limits of ${account.name}`}
                >
                  Change limits
                </Button>
              )}
              {!serverGone && (
                <Button
                  onClick={() => setMode(stopped ? "resume" : "suspend")}
                  aria-label={stopped ? `Let it go on: ${account.name}` : `Suspend ${account.name}`}
                >
                  {stopped ? "Let it go on" : "Suspend"}
                </Button>
              )}
              <Button
                onClick={() => setMode("remove")}
                aria-label={leaving ? `Remove now: ${account.name}` : `Remove ${account.name}`}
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
            to="/panel/projects/$projectId/{-$section}/{-$item}/{-$part}"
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
      <Suspended account={account} />
      {mode === "suspend" && (
        <SuspendAccounts accounts={[account]} onDone={() => setMode("view")} />
      )}
      {mode === "resume" && <ResumeAccounts accounts={[account]} onDone={() => setMode("view")} />}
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
      {isDiskLimitIdle(account) && account.nodeId === "" && ". It does not hold yet"}
      {isDiskLimitIdle(account) && account.nodeId !== "" && (
        <>
          . It does not hold yet:{" "}
          <Link
            to="/console/servers/$serverId/work"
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
