// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  OldBillingService,
  type OldLetters,
  OldLetterTo,
  type OldMover,
  OldMoverState,
} from "@innkeeper/api";
import { Button, Card, Notice, TextArea } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { useState } from "react";
import { useAction } from "../domains/useAction.ts";
import { OldLetterDialog } from "./OldLetterDialog.tsx";

const people = (n: number) => (n === 1 ? "1 customer" : `${n} customers`);

/** The letter that says where everything is now (ADR-0071, decisions 19 to 21). */
export function OldLettersCard({
  letters: l,
  note,
  onNote,
  canManage,
  onChange,
}: {
  letters?: OldLetters;
  note: string;
  onNote: (note: string) => void;
  canManage: boolean;
  onChange: () => Promise<unknown>;
}) {
  const client = createClient(OldBillingService, useTransport());
  const { busy, error, run } = useAction(onChange);
  const { data } = useQuery(OldBillingService.method.listOldMovers, { state: OldMoverState.HERE });
  const [seen, setSeen] = useState<OldMover>();
  if (!l) return null;
  const left = l.unwritten + l.failed;
  const write = (what: string, to: OldLetterTo) =>
    void run(what, () => client.writeToOldClients({ to, note }));
  const minutes = (n: number) => Math.ceil(n / 10);
  const [first] = data?.movers ?? [];
  return (
    <Card
      title="The letter"
      description={`${l.sent + l.waiting === 0 ? "Your customers have heard of nothing yet. " : ""}Once you have looked at how it is here, write to them. The letter says where everything is now, whether their card came along, what is open, and how they get in, with an invitation for 14 days.`}
    >
      <div className="flex flex-col gap-4">
        <ul aria-label="Letters" className="list-disc pl-5 text-sm">
          {l.unwritten > 0 && <li>{people(l.unwritten)} without a letter.</li>}
          {l.sent > 0 && <li>{people(l.sent)} with one.</li>}
          {l.silent > 0 && <li>{people(l.silent)} with one who have not come in yet.</li>}
          {l.failed > 0 && (
            <li>{people(l.failed)} whom it did not reach. The list of who is here says why.</li>
          )}
        </ul>
        {l.waiting > 0 && (
          <div className="flex flex-wrap items-center gap-3">
            <p role="status" className="text-sm">
              {l.waiting === 1 ? "1 letter goes" : `${l.waiting} letters go`} out, about ten a
              minute, so that nobody takes them for spam.
            </p>
            {canManage && (
              <Button
                size="sm"
                busy={busy === "stop"}
                onClick={() => void run("stop", () => client.stopWritingToOldClients({}))}
              >
                Stop
              </Button>
            )}
          </div>
        )}
        {canManage && !l.canSend && (
          <Notice tone="info">
            There is no email relay yet. Set one up under{" "}
            <Link to="/console/settings" hash="email" className="font-medium underline">
              Settings
            </Link>
            , and the letters can go out.
          </Notice>
        )}
        {canManage && l.canSend && (
          <>
            <TextArea
              label="What you want to say besides"
              hint="It stands at the end of each letter. Leave it empty for nothing. The rest is in the language of the customer, English or German."
              rows={3}
              maxLength={2000}
              value={note}
              onChange={(e) => onNote(e.target.value)}
            />
            {error && <Notice tone="danger">{error}</Notice>}
            <div className="flex flex-wrap gap-3">
              {first && <Button onClick={() => setSeen(first)}>Read one first…</Button>}
              {left > 0 && (
                <Button
                  variant="primary"
                  busy={busy === "all"}
                  onClick={() => write("all", OldLetterTo.UNWRITTEN)}
                >
                  Write to {people(left)}
                </Button>
              )}
              {l.silent > 0 && (
                <Button
                  busy={busy === "silent"}
                  onClick={() => write("silent", OldLetterTo.SILENT)}
                >
                  Write again to those who have not come
                </Button>
              )}
            </div>
            {left > 20 && (
              <p className="text-fg-muted text-sm">
                That takes about {minutes(left)} minutes. You need not wait for it.
              </p>
            )}
            {l.silent > 0 && (
              <p className="text-fg-muted text-sm">
                Only those get another one who got theirs three days ago or earlier. The old link
                ends with it.
              </p>
            )}
          </>
        )}
      </div>
      {seen && (
        <OldLetterDialog
          number={seen.number}
          name={seen.name || seen.customerName || `client ${seen.number}`}
          note={note}
          canSend={l.canSend}
          onChange={onChange}
          onClose={() => setSeen(undefined)}
        />
      )}
    </Card>
  );
}
