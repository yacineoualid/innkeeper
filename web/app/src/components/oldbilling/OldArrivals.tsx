// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  OldBillingService,
  OldLetterState,
  type OldMover,
  OldMoverState,
  type ReadOldMoveResponse,
} from "@innkeeper/api";
import {
  Badge,
  Button,
  Card,
  Dialog,
  DialogClose,
  Notice,
  SegmentedControl,
  type Tone,
} from "@innkeeper/ui";
import { keepPreviousData } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { useEffect, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";
import { oldCards } from "../../lib/oldBilling.ts";
import { useAction } from "../domains/useAction.ts";
import { OldLetterDialog } from "./OldLetterDialog.tsx";

const states: Record<OldMoverState, { label: string; tone: Tone }> = {
  [OldMoverState.UNSPECIFIED]: { label: "", tone: "neutral" },
  [OldMoverState.WAITING]: { label: "On the way", tone: "info" },
  [OldMoverState.HERE]: { label: "Is here", tone: "success" },
  [OldMoverState.FAILED]: { label: "Did not work", tone: "danger" },
  [OldMoverState.BACK]: { label: "Went back", tone: "neutral" },
};

/** Those who were asked to come, and what became of it. */
export function OldArrivals({
  data: day,
  note,
  canManage,
  onChange,
}: {
  data: ReadOldMoveResponse;
  /** What the host has to say in its letters. */
  note: string;
  canManage: boolean;
  onChange: () => Promise<unknown>;
}) {
  const client = createClient(OldBillingService, useTransport());
  const stop = useAction(onChange);
  const [state, setState] = useState(OldMoverState.UNSPECIFIED);
  // The numbers after which the pages before this one began.
  const [pages, setPages] = useState<bigint[]>([]);
  const { data, error, refetch } = useQuery(
    OldBillingService.method.listOldMovers,
    { state, after: pages.at(-1) ?? 0n },
    { placeholderData: keepPreviousData },
  );
  // It goes on in the background: the list is read again whenever a number has changed.
  const stamp = [
    ...[day.waiting, day.here, day.failed, day.back, day.cards?.unasked, day.cards?.asking],
    ...[day.letters?.waiting, day.letters?.sent, day.letters?.failed],
  ].join(" ");
  // biome-ignore lint/correctness/useExhaustiveDependencies: again for each change
  useEffect(() => void refetch(), [stamp, refetch]);
  const all = day.waiting + day.here + day.failed;
  const kinds = (
    [
      [OldMoverState.UNSPECIFIED, "All"],
      [OldMoverState.HERE, `Here (${day.here})`],
      [OldMoverState.FAILED, `Did not work (${day.failed})`],
      [OldMoverState.BACK, `Went back (${day.back})`],
    ] as const
  ).filter(
    ([s]) =>
      s === OldMoverState.UNSPECIFIED ||
      s === state ||
      (s === OldMoverState.HERE && day.here > 0) ||
      (s === OldMoverState.FAILED && day.failed > 0) ||
      (s === OldMoverState.BACK && day.back > 0),
  );
  return (
    <Card
      title="Who is here"
      description={
        day.failed > 0
          ? "Where something did not work, nothing was changed. Look at why, and bring them again above."
          : "Look at some of them, before you go on: what they have, what they owe, and their next bill."
      }
    >
      <div className="flex flex-col gap-4">
        {day.waiting > 0 && (
          <div className="flex flex-col gap-2">
            <label className="flex flex-col gap-1 text-sm">
              {day.waiting === 1 ? "1 client is" : `${day.waiting} clients are`} on the way
              <progress
                className="h-2 w-full accent-primary"
                max={all}
                value={day.here + day.failed}
              />
            </label>
            {canManage && (
              <div>
                <Button
                  busy={stop.busy === "stop"}
                  onClick={() => void stop.run("stop", () => client.stopMovingOldClients({}))}
                >
                  Stop
                </Button>
              </div>
            )}
          </div>
        )}
        {stop.error && <Notice tone="danger">{stop.error}</Notice>}
        {day.late.length > 0 && (
          <Notice tone="warning" title="Domains that are not here yet">
            <ul aria-label="Domains that are not here yet" className="list-disc pl-5">
              {day.late.map((l) => (
                <li key={l.domain} className="break-words">
                  {l.domain} of {l.customerName}: {l.text}
                </li>
              ))}
            </ul>
            <p>
              It is tried again each hour. If you do not want to wait, give it to them under
              Products and plans → Domains.
            </p>
          </Notice>
        )}
        {kinds.length > 2 && (
          <SegmentedControl
            legend="Whom to show"
            hideLegend
            name="old-movers"
            options={kinds.map(([s, label]) => ({ value: String(s), label }))}
            value={String(state)}
            onChange={(s) => {
              setPages([]);
              setState(Number(s));
            }}
          />
        )}
        {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
        {!data && !error && <p className="text-fg-muted">Loading…</p>}
        {data && data.movers.length === 0 && <p className="text-fg-muted">There is nobody here.</p>}
        {data && data.movers.length > 0 && (
          <ul aria-label="Who is here" className="divide-y divide-line">
            {data.movers.map((m) => (
              <Mover
                key={String(m.number)}
                mover={m}
                note={note}
                canManage={canManage}
                canSend={day.letters?.canSend ?? false}
                onChange={onChange}
              />
            ))}
          </ul>
        )}
        {data && (pages.length > 0 || data.next > 0n) && (
          <div className="flex flex-wrap items-center gap-3">
            {pages.length > 0 && (
              <Button size="sm" onClick={() => setPages(pages.slice(0, -1))}>
                The ones before
              </Button>
            )}
            {data.next > 0n && (
              <Button size="sm" onClick={() => setPages([...pages, data.next])}>
                The next ones
              </Button>
            )}
          </div>
        )}
      </div>
    </Card>
  );
}

/** What became of the letter to somebody. */
function letterText(m: OldMover): string {
  const to = m.letterTo.join(", ");
  switch (m.letter) {
    case OldLetterState.WAITING:
      return "Their letter goes out soon.";
    case OldLetterState.SENT:
      return `Written to on ${formatTime(m.letterAt)}, at ${to}. ${m.getsIn ? "They have a passkey here." : "They have not come in yet."}`;
    case OldLetterState.FAILED:
      return `The letter did not get through: ${m.letterProblem}`;
    default:
      return m.getsIn ? "They have a passkey here." : "Nobody has written to them yet.";
  }
}

function Mover({
  mover: m,
  note,
  canManage,
  canSend,
  onChange,
}: {
  mover: OldMover;
  note: string;
  canManage: boolean;
  canSend: boolean;
  onChange: () => Promise<unknown>;
}) {
  const client = createClient(OldBillingService, useTransport());
  const back = useAction(onChange);
  const [asking, setAsking] = useState(false);
  const [writing, setWriting] = useState(false);
  const name = m.name || m.customerName || `Client ${m.number}`;
  const here = m.state === OldMoverState.HERE;
  return (
    <li className="flex flex-wrap items-start justify-between gap-3 py-3">
      <div className="flex min-w-0 flex-1 basis-64 flex-col gap-1 text-sm">
        <p className="flex flex-wrap items-center gap-2">
          {here && m.customerId ? (
            <Link
              to="/console/customers/$customerId"
              params={{ customerId: m.customerId }}
              className="break-words font-medium underline"
            >
              {name}
            </Link>
          ) : (
            <span className="break-words font-medium">{name}</span>
          )}
          <Badge tone={states[m.state].tone}>{states[m.state].label}</Badge>
        </p>
        <p className="text-fg-muted">
          Client {String(m.number)}
          {here && m.cameAt && ` · since ${formatTime(m.cameAt)}`}
          {here && oldCards[m.card] && ` · ${oldCards[m.card]}`}
        </p>
        {m.problem && <p className="break-words">{m.problem}</p>}
        {here && <p className="break-words">{letterText(m)}</p>}
        {back.error && !asking && <Notice tone="danger">{back.error}</Notice>}
      </div>
      {canManage && here && (
        <div className="flex flex-wrap gap-2">
          <Button size="sm" aria-label={`Letter: ${name}`} onClick={() => setWriting(true)}>
            Letter…
          </Button>
          <Button size="sm" aria-label={`Take back: ${name}`} onClick={() => setAsking(true)}>
            Take back…
          </Button>
        </div>
      )}
      {writing && (
        <OldLetterDialog
          number={m.number}
          name={name}
          note={note}
          canSend={canSend}
          onChange={onChange}
          onClose={() => setWriting(false)}
        />
      )}
      <Dialog
        open={asking}
        onOpenChange={setAsking}
        title={`Take ${name} back?`}
        description="Their contracts here go, and so does what came into the books. Their projects are WHMCS's again. That works as long as nothing has happened here."
      >
        <div className="flex flex-col gap-4">
          {back.error && <Notice tone="danger">{back.error}</Notice>}
          <div className="flex flex-wrap justify-end gap-3">
            <DialogClose asChild>
              <Button>Keep them here</Button>
            </DialogClose>
            <Button
              variant="danger"
              busy={back.busy === "back"}
              onClick={() =>
                void back
                  .run("back", () => client.takeOldClientBack({ number: m.number }))
                  .then((ok) => ok && setAsking(false))
              }
            >
              Take them back
            </Button>
          </div>
        </div>
      </Dialog>
    </li>
  );
}
