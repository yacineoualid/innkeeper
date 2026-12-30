// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  OldBillingService,
  type OldBook,
  type OldNeed,
  OldNeedKind,
  type ReadOldMoveResponse,
} from "@innkeeper/api";
import { Badge, Button, Card, Checkbox, Notice } from "@innkeeper/ui";
import { keepPreviousData, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { Check, Circle } from "lucide-react";
import { type ReactNode, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";
import { useAction } from "../domains/useAction.ts";
import { OldArrivals } from "./OldArrivals.tsx";
import { OldCardsCard } from "./OldCardsCard.tsx";
import { OldComing } from "./OldComing.tsx";
import { OldLettersCard } from "./OldLettersCard.tsx";

/** The day on which the clients of a WHMCS come here, step by step (ADR-0071). */
export function OldMove({
  book,
  from,
  canManage,
  onTry,
}: {
  /** What was read. The memory of who is here outlives it. */
  book?: OldBook;
  /** The addresses from which this server asks. */
  from: string[];
  canManage: boolean;
  /** Shows what is to be decided. */
  onTry: () => void;
}) {
  const queries = useQueryClient();
  const { data, error, isPending } = useQuery(
    OldBillingService.method.readOldMove,
    {},
    {
      placeholderData: keepPreviousData,
      refetchInterval: ({ state: { data } }) => (data && underWay(data) ? 2_000 : false),
    },
  );
  const [note, setNote] = useState<string>();
  if (isPending) return <p className="text-fg-muted">Loading…</p>;
  if (!data) return <Notice tone="danger">{errorMessage(error)}</Notice>;
  // The lists on this page change with it.
  const again = () => queries.invalidateQueries();
  const known = data.waiting + data.here + data.failed + data.back;
  const said = note ?? data.letters?.note ?? "";
  return (
    <>
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      <Needs data={data} canManage={canManage} onTry={onTry} onChange={again} />
      {book && canManage && <OldComing data={data} onTry={onTry} onChange={again} />}
      {known > 0 && <OldArrivals data={data} note={said} canManage={canManage} onChange={again} />}
      {data.here > 0 && (
        <>
          <OldCardsCard cards={data.cards} from={from} canManage={canManage} onChange={again} />
          <FirstBills on={data.renewalsOn} />
          <OldLettersCard
            letters={data.letters}
            note={said}
            onNote={setNote}
            canManage={canManage}
            onChange={again}
          />
        </>
      )}
    </>
  );
}

/** Whether something of it goes on in the background. */
export const underWay = (d: ReadOldMoveResponse) =>
  d.waiting > 0 || Boolean(d.cards?.asking) || (d.letters?.waiting ?? 0) > 0;

const needWords: Record<OldNeedKind, string> = {
  [OldNeedKind.UNSPECIFIED]: "",
  [OldNeedKind.SELLER]: "Say who sells",
  [OldNeedKind.READ]: "Read the database of WHMCS",
  [OldNeedKind.KNOWN]: "Compare the sums",
  [OldNeedKind.PRODUCTS]: "Say what each product becomes",
  [OldNeedKind.STOPPED]: "Stop WHMCS",
  [OldNeedKind.LAST]: "Read the last database",
};

/** What has to be done before anybody comes, in its order. */
function Needs({
  data,
  canManage,
  onTry,
  onChange,
}: {
  data: ReadOldMoveResponse;
  canManage: boolean;
  onTry: () => void;
  onChange: () => Promise<unknown>;
}) {
  const more = (n: OldNeed): ReactNode => {
    switch (n.kind) {
      case OldNeedKind.SELLER:
        return (
          !n.done && (
            <Link
              to="/console/sales/{-$section}"
              params={{ section: "seller" }}
              className="font-medium underline"
            >
              Seller
            </Link>
          )
        );
      case OldNeedKind.KNOWN:
      case OldNeedKind.PRODUCTS:
        return (
          !n.done && (
            <div>
              <Button size="sm" onClick={onTry}>
                {n.kind === OldNeedKind.KNOWN ? "Show the sums" : "Show the products"}
              </Button>
            </div>
          )
        );
      case OldNeedKind.STOPPED:
        return <Stopped data={data} canManage={canManage} onChange={onChange} />;
      default:
        return null;
    }
  };
  return (
    <Card
      title="Before anybody comes"
      description="Best on a morning on which you have time. Nobody hears of it: no customer gets an email until you send one."
    >
      <ol className="flex flex-col divide-y divide-line">
        {data.needs.map((n) => (
          <li key={n.kind} className="flex items-start gap-3 py-3">
            {n.done ? (
              <Check aria-hidden size={18} className="mt-0.5 shrink-0 text-success-fg" />
            ) : (
              <Circle aria-hidden size={18} className="mt-0.5 shrink-0 text-fg-muted" />
            )}
            <div className="flex min-w-0 flex-1 flex-col gap-2 text-sm">
              <p className="flex flex-wrap items-center gap-2">
                <span className="font-medium">{needWords[n.kind]}</span>
                {n.done && <Badge tone="success">Done</Badge>}
              </p>
              {!n.done && n.text && <p className="max-w-prose break-words">{n.text}</p>}
              {n.kind === OldNeedKind.LAST && n.done && data.sentAt && (
                <p className="text-fg-muted">It came on {formatTime(data.sentAt)}.</p>
              )}
              {more(n)}
            </div>
          </li>
        ))}
      </ol>
    </Card>
  );
}

/** That WHMCS writes no bills any more. Innkeeper cannot see it, so somebody says so. */
function Stopped({
  data,
  canManage,
  onChange,
}: {
  data: ReadOldMoveResponse;
  canManage: boolean;
  onChange: () => Promise<unknown>;
}) {
  const client = createClient(OldBillingService, useTransport());
  const { busy, error, run } = useAction(onChange);
  const [job, setJob] = useState(false);
  const [closed, setClosed] = useState(false);
  const say = (stopped: boolean) => void run("say", () => client.sayOldStopped({ stopped }));
  if (data.stoppedAt) {
    return (
      <>
        <p className="text-fg-muted">
          On {formatTime(data.stoppedAt)}
          {data.stoppedBy && `, says ${data.stoppedBy}`}. From then on nobody is billed, and no
          domain is renewed, until its client is here.
        </p>
        {error && <Notice tone="danger">{error}</Notice>}
        {canManage && data.here === 0 && (
          <div>
            <Button size="sm" busy={busy === "say"} onClick={() => say(false)}>
              It runs again
            </Button>
          </div>
        )}
      </>
    );
  }
  if (!canManage) return null;
  return (
    <div className="flex max-w-prose flex-col gap-3">
      <p className="text-fg-muted">
        Do both right before you take the last dump. Should something go wrong, you can turn them on
        again as long as nobody is here.
      </p>
      <Checkbox
        label="The job with cron.php does not run any more"
        hint="It is a line in the crontab of the server with WHMCS. Without it, WHMCS writes no bills, charges no cards, renews no domains and suspends nobody."
        checked={job}
        onChange={(e) => setJob(e.target.checked)}
      />
      <Checkbox
        label="WHMCS is in maintenance mode"
        hint="In WHMCS, under Configuration, System Settings, General Settings. Then nobody orders or pays there any more. You still get in yourself."
        checked={closed}
        onChange={(e) => setClosed(e.target.checked)}
      />
      {error && <Notice tone="danger">{error}</Notice>}
      <div>
        <Button
          variant="primary"
          disabled={!job || !closed}
          busy={busy === "say"}
          onClick={() => say(true)}
        >
          WHMCS is stopped
        </Button>
      </div>
    </div>
  );
}

/** Whether Innkeeper writes bills by itself. The host looks at the first ones. */
function FirstBills({ on }: { on: boolean }) {
  const renewals = (
    <Link
      to="/console/sales/{-$section}"
      params={{ section: "renewals" }}
      className="font-medium underline"
    >
      Renewals
    </Link>
  );
  return (
    <Card title="The first bills">
      <p className="max-w-prose text-sm">
        {on ? (
          <>
            Innkeeper writes this firm's bills by itself, each one some days before it is due. Under{" "}
            {renewals}, you see the next ones.
          </>
        ) : (
          <>
            Nobody writes bills just now. Under {renewals}, you see what will be billed next. Look
            at some whom you know, and turn it on there.
          </>
        )}
      </p>
    </Card>
  );
}
