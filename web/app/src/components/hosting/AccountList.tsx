// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { type Account, AccountState, HostingService } from "@innkeeper/api";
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
import { StepUpCancelled } from "../../lib/stepup.ts";
import { Card } from "../AreaShell.tsx";
import { Badge } from "../Badge.tsx";
import { Button, Notice } from "../Form.tsx";
import { useStepUp } from "../StepUp.tsx";
import { LimitsFields } from "./LimitsFields.tsx";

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
              <AccountItem key={a.id} account={a} canManage={canManage} onChange={refetch} />
            ))}
          </ul>
        )}
      </div>
    </Card>
  );
}

function AccountItem({
  account,
  canManage,
  onChange,
}: {
  account: Account;
  canManage: boolean;
  onChange: () => Promise<unknown>;
}) {
  const transport = useTransport();
  const stepUp = useStepUp();
  const [mode, setMode] = useState<"view" | "edit" | "remove">("view");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const { label, tone } = describeState(account.state);
  const detail = stateDetail(account);
  const serverGone = account.state === AccountState.SERVER_REMOVED;
  const where = account.nodeName || "its server";

  async function remove() {
    setBusy(true);
    setError(undefined);
    try {
      const hosting = createClient(HostingService, transport);
      await stepUp(() => hosting.removeAccount({ id: account.id }));
      setMode("view");
      await onChange();
    } catch (e) {
      if (!(e instanceof StepUpCancelled)) setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  function show(next: typeof mode) {
    setError(undefined);
    setMode(next);
  }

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
              {!serverGone && (
                <Button
                  onClick={() => show("edit")}
                  aria-label={`Change the limits of ${account.name}`}
                >
                  Change limits
                </Button>
              )}
              <Button onClick={() => show("remove")} aria-label={`Remove ${account.name}`}>
                Remove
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
        <LimitsEditor account={account} onDone={() => show("view")} onChange={onChange} />
      )}
      {mode === "remove" && (
        <Notice tone="warning">
          <div className="flex flex-col gap-3">
            <p>
              {serverGone
                ? `The server of ${account.name} was removed, so nothing on it changes. The account is removed from Innkeeper and its name can be used again.`
                : `Removing ${account.name} deletes its Linux user and its home directory on ${where}, with every file in it. Innkeeper does not back them up yet, so this cannot be undone.`}
            </p>
            <div className="flex flex-wrap gap-2">
              <Button variant="danger" busy={busy} onClick={() => void remove()}>
                Remove {account.name}
              </Button>
              <Button onClick={() => show("view")} disabled={busy}>
                Keep
              </Button>
            </div>
          </div>
        </Notice>
      )}
      {error && <Notice tone="danger">{error}</Notice>}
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
