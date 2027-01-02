// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { type Advice, AdviceService } from "@innkeeper/api";
import { Aside, Button, buttonClasses, Checks, Field, Notice, textLink } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { type ReactNode, useState } from "react";
import { errorMessage } from "../../../lib/errors.ts";
import { formatTime } from "../../../lib/format.ts";
import { linkOf } from "../../../lib/needs.ts";
import type { Looked } from "../../../lib/security.ts";
import { Opens } from "../../Opens.tsx";

/** What was looked at, each with how it is, and with the button that makes it better. */
export function LookedAt({
  projectId,
  rows,
  changed,
  canManage,
  onChange,
}: {
  projectId: string;
  rows: Looked[];
  /** The files that are not as their makers published them. They open at the side. */
  changed: ReactNode;
  canManage: boolean;
  onChange: () => Promise<unknown>;
}) {
  const [open, setOpen] = useState<string>();
  const one = rows.find((r) => r.id === open);
  return (
    <section
      aria-labelledby="looked-at"
      className="rounded-xl border border-line bg-surface px-5 py-5"
    >
      <h2 id="looked-at" className="sr-only">
        What we looked at
      </h2>
      <Checks
        label="What we looked at"
        checks={rows.map((r) => {
          const more = !!r.advice || r.id === "changed";
          return {
            id: r.id,
            state: r.state,
            title: r.title,
            children: r.says && <p className="[overflow-wrap:anywhere]">{r.says}.</p>,
            action: (r.button || more) && (
              <span className="flex flex-wrap items-center gap-x-4 gap-y-2">
                {more && (
                  <button
                    type="button"
                    className={textLink}
                    onClick={() => setOpen(r.id)}
                    aria-label={`More: ${r.title}`}
                  >
                    More
                  </button>
                )}
                {r.button && canManage && <To row={r} />}
              </span>
            ),
          };
        })}
      />
      {one && (
        <Aside open title={one.title} onClose={() => setOpen(undefined)}>
          {one.advice ? (
            <OneAdvice
              key={one.id}
              projectId={projectId}
              row={one}
              advice={one.advice}
              canManage={canManage}
              onAway={async () => {
                setOpen(undefined);
                await onChange();
              }}
            />
          ) : (
            <>
              <p className="text-fg-muted">
                If you or somebody of yours changed it, say that it belongs here. If nobody did,
                somebody broke in: put the original back, and give everybody a new password.
              </p>
              {changed}
            </>
          )}
        </Aside>
      )}
    </section>
  );
}

function To({ row }: { row: Looked }) {
  if (!row.button) return null;
  const { to, search } = linkOf(row.button.to);
  return (
    <Link
      to={to}
      search={search}
      className={buttonClasses()}
      aria-label={`${row.button.label}: ${row.title}`}
    >
      {row.button.label}
    </Link>
  );
}

/** Why something is not right, what to do, and how to put it away for a year. */
function OneAdvice({
  projectId,
  row,
  advice: a,
  canManage,
  onAway,
}: {
  projectId: string;
  row: Looked;
  advice: Advice;
  canManage: boolean;
  onAway: () => Promise<unknown>;
}) {
  const client = createClient(AdviceService, useTransport());
  const [asks, setAsks] = useState(false);
  const [reason, setReason] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  async function putAway() {
    setBusy(true);
    setError(undefined);
    try {
      await client.putProjectAdviceAway({ projectId, adviceId: a.id, reason });
      await onAway();
    } catch (e) {
      setError(errorMessage(e));
      setBusy(false);
    }
  }
  return (
    <>
      <p>{a.why}</p>
      {a.details.length > 0 && (
        <ul className="list-disc ps-5">
          {a.details.map((d) => (
            <li key={d} className="[overflow-wrap:anywhere]">
              {d}
            </li>
          ))}
        </ul>
      )}
      <p>{a.what}</p>
      {canManage && (
        <>
          <div>
            <To row={row} />
          </div>
          <div className="border-y border-line">
            <Opens
              title="Not for us"
              says="Off the list for everybody, for a year or until it gets worse"
              open={asks}
              onToggle={() => setAsks(!asks)}
            >
              <div className="flex flex-col gap-3">
                <Field
                  label="Why (optional)"
                  hint="So that somebody else knows next year."
                  maxLength={500}
                  value={reason}
                  onChange={(e) => setReason(e.target.value)}
                />
                {error && <Notice tone="danger">{error}</Notice>}
                <div>
                  <Button busy={busy} onClick={() => void putAway()}>
                    Put it away
                  </Button>
                </div>
              </div>
            </Opens>
          </div>
        </>
      )}
    </>
  );
}

/** What somebody took off the list, and why. */
export function PutAway({
  projectId,
  away,
  canManage,
  onChange,
}: {
  projectId: string;
  away: Advice[];
  canManage: boolean;
  onChange: () => Promise<unknown>;
}) {
  const client = createClient(AdviceService, useTransport());
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState<string>();
  const [error, setError] = useState<string>();
  if (away.length === 0) return null;
  async function back(a: Advice) {
    setBusy(a.id);
    setError(undefined);
    try {
      await client.takeProjectAdviceBack({ projectId, adviceId: a.id });
      await onChange();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(undefined);
    }
  }
  return (
    <div className="rounded-xl border border-line bg-surface px-5 text-sm">
      <Opens
        title="What you have put away"
        says={away.length === 1 ? "One thing" : `${away.length} things`}
        open={open}
        onToggle={() => setOpen(!open)}
      >
        {error && <Notice tone="danger">{error}</Notice>}
        <ul aria-label="Put away" className="divide-y divide-line">
          {away.map((a) => (
            <li key={a.id} className="flex flex-wrap items-center justify-between gap-3 py-2">
              <span className="flex min-w-48 flex-1 flex-col">
                <span className="font-medium [overflow-wrap:anywhere]">{a.title}</span>
                <span className="text-xs text-fg-muted">
                  {a.putAway?.by || "Somebody"}, {a.putAway?.at && formatTime(a.putAway.at)}
                  {a.putAway?.reason && `: ${a.putAway.reason}`}
                </span>
              </span>
              {canManage && (
                <Button
                  aria-label={`On the list again: ${a.title}`}
                  busy={busy === a.id}
                  disabled={busy !== undefined}
                  onClick={() => void back(a)}
                >
                  On the list again
                </Button>
              )}
            </li>
          ))}
        </ul>
      </Opens>
    </div>
  );
}
