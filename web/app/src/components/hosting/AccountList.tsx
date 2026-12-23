// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { type Account, AccountState, HostingService } from "@innkeeper/api";
import { Badge, Button, Card, Notice } from "@innkeeper/ui";
import { RefreshCw } from "lucide-react";
import { type FormEvent, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";
import {
  canChange,
  describeLimits,
  describeState,
  draftFrom,
  hasProblem,
  limitsFrom,
  refreshInterval,
  sameLimits,
  stateDetail,
} from "../../lib/hosting.ts";
import { LimitsFields } from "./LimitsFields.tsx";
import { KeepAccount, RemoveAccount } from "./RemoveAccount.tsx";

/** The hosting accounts, with changes and removal for managers. */
export function AccountList({ canManage }: { canManage: boolean }) {
  const { data, error, isPending, isRefetching, refetch } = useQuery(
    HostingService.method.listAccounts,
    {},
    { refetchInterval: (query) => refreshInterval(query.state.data?.accounts ?? []) },
  );
  const accounts = data?.accounts ?? [];

  return (
    <Card title="Accounts">
      <div className="flex flex-col gap-4">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <p className="text-fg-muted">
            {accounts.length > 0 &&
              `${accounts.length} ${accounts.length === 1 ? "account" : "accounts"}`}
          </p>
          <Button busy={isRefetching} onClick={() => void refetch()}>
            {!isRefetching && <RefreshCw aria-hidden size={14} />}
            Refresh
          </Button>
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
      <p className="text-sm">{describeLimits(account.limits)}</p>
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
        <LimitsEditor account={account} onDone={() => setMode("view")} onChange={onChange} />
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

/** A form that changes an account's limits. */
function LimitsEditor({
  account,
  onDone,
  onChange,
}: {
  account: Account;
  onDone: () => void;
  onChange: () => Promise<unknown>;
}) {
  const transport = useTransport();
  const [draft, setDraft] = useState(() => draftFrom(account.limits));
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();

  async function save(event: FormEvent) {
    event.preventDefault();
    const parsed = limitsFrom(draft);
    if ("error" in parsed) {
      setError(parsed.error);
      return;
    }
    if (sameLimits(parsed.limits, account.limits)) {
      onDone();
      return;
    }
    setBusy(true);
    setError(undefined);
    try {
      await createClient(HostingService, transport).updateAccount({
        id: account.id,
        limits: parsed.limits,
      });
      await onChange();
      onDone();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <form
      onSubmit={save}
      noValidate
      aria-label={`Limits of ${account.name}`}
      className="flex flex-col gap-3 rounded-md border border-line p-3"
    >
      <LimitsFields legend={`New limits for ${account.name}`} draft={draft} onChange={setDraft} />
      <p className="text-xs text-fg-muted">
        {account.nodeName || "The server"} applies the new limits as soon as it gets them.
      </p>
      {error && <Notice tone="danger">{error}</Notice>}
      <div className="flex flex-wrap gap-2">
        <Button type="submit" variant="primary" busy={busy}>
          Save limits
        </Button>
        <Button onClick={onDone} disabled={busy}>
          Cancel
        </Button>
      </div>
    </form>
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
