// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  OldBillingService,
  type OldBook,
  type OldClient,
  OldClientsShown,
  OldReason,
} from "@innkeeper/api";
import { Badge, Button, Card, Field, Notice, SegmentedControl, Switch } from "@innkeeper/ui";
import { keepPreviousData } from "@tanstack/react-query";
import { useState } from "react";
import { useDebounced } from "../../lib/debounce.ts";
import { errorMessage } from "../../lib/errors.ts";
import { oldAmount, oldDifference, oldReasons, oldWords } from "../../lib/oldBilling.ts";
import { useAction } from "../domains/useAction.ts";
import { OneOldClient } from "./OneOldClient.tsx";

/** Which clients are listed. */
export interface Shown {
  kind: "all" | "decide" | "different" | "behind";
  /** Only those whose sums differ for this reason. */
  reason?: OldReason;
}

const kinds = [
  { value: "all", label: "All" },
  { value: "decide", label: "To decide" },
  { value: "different", label: "Another sum" },
  { value: "behind", label: "Staying behind" },
] as const;

const asked: Record<Shown["kind"], OldClientsShown> = {
  all: OldClientsShown.UNSPECIFIED,
  decide: OldClientsShown.TO_DECIDE,
  different: OldClientsShown.DIFFERENT,
  behind: OldClientsShown.BEHIND,
};

/** All clients there, with what would become of each. */
export function OldClients({
  book,
  shown,
  onShown,
  canManage,
  onChange,
}: {
  book: OldBook;
  shown: Shown;
  onShown: (shown: Shown) => void;
  canManage: boolean;
  onChange: () => Promise<unknown>;
}) {
  const client = createClient(OldBillingService, useTransport());
  const [text, setText] = useState("");
  const search = useDebounced(text.trim(), 300);
  // The numbers after which the pages before this one began.
  const [pages, setPages] = useState<bigint[]>([]);
  const first = () => setPages([]);
  const { data, error, refetch } = useQuery(
    OldBillingService.method.listOldClients,
    {
      shown: asked[shown.kind],
      reason: shown.reason ?? OldReason.UNSPECIFIED,
      search,
      after: pages.at(-1) ?? 0n,
    },
    { placeholderData: keepPreviousData },
  );
  const again = () => Promise.all([refetch(), onChange()]);
  const everybody = useAction(again);
  return (
    <Card
      title="Clients"
      description={`${book.coming} of ${book.clients} would come. ${book.withNothing} have nothing, owe nothing and have no credit.`}
    >
      <div className="flex flex-col gap-4">
        {canManage && book.withNothing > 0 && (
          <Switch
            label="Bring those who have nothing, too"
            hint="After ten years, that is often more than half of all. Only take them along if you know what for."
            checked={book.everybody}
            disabled={everybody.busy !== ""}
            onChange={(on) =>
              void everybody.run("everybody", () => client.setOldClientsWanted({ everybody: on }))
            }
          />
        )}
        {everybody.error && <Notice tone="danger">{everybody.error}</Notice>}
        <div className="flex flex-wrap items-end gap-4">
          <SegmentedControl
            legend="Which clients"
            hideLegend
            name="old-clients"
            options={[...kinds]}
            value={shown.kind}
            onChange={(kind) => {
              first();
              onShown({ kind });
            }}
          />
          <div className="min-w-0 flex-1 basis-64">
            <Field
              label="Find"
              type="search"
              placeholder="Name, email address, domain or number"
              value={text}
              onChange={(e) => {
                first();
                setText(e.target.value);
              }}
            />
          </div>
        </div>
        {shown.reason !== undefined && (
          <p className="flex flex-wrap items-center gap-3 text-sm">
            Only those with another sum because of this: {oldReasons[shown.reason].label}.
            <Button size="sm" onClick={() => onShown({ kind: shown.kind })}>
              Show all with another sum
            </Button>
          </p>
        )}
        {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
        {!data && !error && <p className="text-fg-muted">Loading…</p>}
        {data && data.clients.length === 0 && (
          <p className="text-fg-muted">
            {search ? "Nobody is found by that." : "There is nobody here."}
          </p>
        )}
        {data && data.clients.length > 0 && (
          <>
            <ul aria-label="Clients" className="divide-y divide-line">
              {data.clients.map((c) => (
                <Row key={String(c.number)} client={c} canManage={canManage} onChange={again} />
              ))}
            </ul>
            <div className="flex flex-wrap items-center gap-3 text-sm">
              <span className="text-fg-muted">
                {data.all === 1 ? "1 client" : `${data.all} clients`}
              </span>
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
          </>
        )}
      </div>
    </Card>
  );
}

function Row({
  client: c,
  canManage,
  onChange,
}: {
  client: OldClient;
  canManage: boolean;
  onChange: () => Promise<unknown>;
}) {
  const [open, setOpen] = useState(false);
  const does = open ? "Close" : c.open > 0 ? `Decide ${c.open}` : "Open";
  const amount = (text: string) => oldAmount(text, c.currency);
  const money = [c.owed, c.credit, c.yearThere, c.yearHere].some((a) => Number(a) !== 0);
  return (
    <li className="flex flex-col gap-3 py-3">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="flex min-w-0 flex-1 basis-64 flex-col gap-1">
          <p className="flex flex-wrap items-center gap-2">
            <span className="break-words font-medium">{c.name || "Without a name"}</span>
            <Badge tone={oldWords[c.word].tone}>{oldWords[c.word].label}</Badge>
          </p>
          <p className="break-words text-fg-muted text-sm">
            Client {String(c.number)} · {c.email || "no email address"}
            {c.status !== "Active" && ` · ${c.status} there`}
          </p>
          <p className="break-words text-sm">{c.text}</p>
          {money && (
            <p className="text-sm">
              Owes {amount(c.owed)}
              {Number(c.credit) !== 0 && `, has ${amount(c.credit)} of credit`}
              {c.yearThere !== "" && `, is billed ${amount(c.yearThere)} in a year`}
              {c.yearThere !== "" &&
                (c.differences.length === 0
                  ? ", and the same here"
                  : `, and ${amount(c.yearHere)} here (${c.differences
                      .map(
                        (d) =>
                          `${oldReasons[d.reason].label}: ${oldDifference(d.amount, c.currency)}`,
                      )
                      .join(", ")})`)}
              .
            </p>
          )}
        </div>
        <Button
          size="sm"
          aria-expanded={open}
          aria-label={`${does}: ${c.name || `client ${c.number}`}`}
          onClick={() => setOpen(!open)}
        >
          {does}
        </Button>
      </div>
      {open && <OneOldClient number={c.number} canManage={canManage} onChange={onChange} />}
    </li>
  );
}
