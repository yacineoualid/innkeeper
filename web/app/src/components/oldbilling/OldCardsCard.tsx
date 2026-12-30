// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { OldBillingService, type OldCards } from "@innkeeper/api";
import { Button, Card, Notice } from "@innkeeper/ui";
import { useState } from "react";
import { formatTime } from "../../lib/format.ts";
import { useAction } from "../domains/useAction.ts";
import { AskForm } from "./AskForm.tsx";

/** With which cards those pay who are here (ADR-0071, decision 18). */
export function OldCardsCard({
  cards: c,
  from,
  canManage,
  onChange,
}: {
  cards?: OldCards;
  /** The addresses from which this server asks. */
  from: string[];
  canManage: boolean;
  onChange: () => Promise<unknown>;
}) {
  const client = createClient(OldBillingService, useTransport());
  const stop = useAction(onChange);
  const [again, setAgain] = useState(false);
  if (!c) return null;
  const asked = c.clients - c.unasked;
  const cards = (n: number, one: string, many: string) => n > 0 && `${n} ${n === 1 ? one : many}`;
  const results = [
    cards(c.kept, "pays with their card here.", "pay with their cards here."),
    cards(c.there, "had another way to pay here already.", "had another way to pay here already."),
    cards(c.none, "has saved no card.", "have saved no card."),
    cards(
      c.elsewhere,
      "has theirs at another service than Stripe, or in WHMCS itself.",
      "have theirs at another service than Stripe, or in WHMCS itself.",
    ),
    cards(
      c.gone,
      "has one that Stripe does not have any more, or that has run out.",
      "have one that Stripe does not have any more, or that has run out.",
    ),
    cards(
      c.taken,
      "has one with which another customer pays here.",
      "have one with which another customer pays here.",
    ),
  ].filter(Boolean);
  const lost = c.elsewhere + c.gone + c.taken;
  return (
    <Card
      title="Their cards"
      description="WHMCS knows by which names Stripe knows a client and their card. Innkeeper asks for them, and looks whether your account at Stripe has both. Then their next bills are paid with it here. The number of the card stays at Stripe."
    >
      <div className="flex flex-col gap-4">
        {c.asking && (
          <div className="flex flex-col gap-2">
            <label className="flex flex-col gap-1 text-sm">
              Asked for {asked} of {c.clients} clients at {c.url}
              <progress className="h-2 w-full accent-primary" max={c.clients} value={asked} />
            </label>
            {canManage && (
              <div>
                <Button
                  busy={stop.busy === "stop"}
                  onClick={() => void stop.run("stop", () => client.stopAskingOldCards({}))}
                >
                  Stop
                </Button>
              </div>
            )}
          </div>
        )}
        {stop.error && <Notice tone="danger">{stop.error}</Notice>}
        {c.problem && (
          <Notice tone="warning" title="It ended before all were asked for">
            <p className="break-words">{c.problem}</p>
          </Notice>
        )}
        {results.length > 0 && (
          <ul aria-label="What became of the cards" className="list-disc pl-5 text-sm">
            {results.map((r) => (
              <li key={String(r)}>{r}</li>
            ))}
          </ul>
        )}
        {lost > 0 && (
          <p className="max-w-prose text-fg-muted text-sm">
            Whoever had a card that did not come is told so in the letter: they enter it here once.
          </p>
        )}
        {c.askedAt && !c.asking && (
          <p className="max-w-prose text-fg-muted text-sm">
            Asked at {c.url}, until {formatTime(c.askedAt)}. The key is deleted.
            {c.unasked > 0 &&
              ` Of ${c.unasked === 1 ? "1 client" : `${c.unasked} clients`} nobody has asked yet.`}
          </p>
        )}
        {canManage &&
          !c.asking &&
          (!c.url || again ? (
            <AskForm
              name="Ask WHMCS for cards"
              may="GetPayMethods"
              hint="It is kept sealed, and deleted as soon as all clients are asked for."
              submit="Ask for their cards"
              url={c.url}
              inside={c.inside}
              from={from}
              onAsk={(asked) => client.askOldCards(asked)}
              onChange={onChange}
              onDone={() => setAgain(false)}
            />
          ) : (
            <div>
              <Button onClick={() => setAgain(true)}>Ask again…</Button>
            </div>
          ))}
      </div>
    </Card>
  );
}
