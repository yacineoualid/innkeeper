// SPDX-License-Identifier: AGPL-3.0-only

import type { Timestamp } from "@bufbuild/protobuf/wkt";
import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { OldBillingService, OldOddKind, type OldWords } from "@innkeeper/api";
import { Button, Card, Notice } from "@innkeeper/ui";
import { useState } from "react";
import { formatDate, formatTime } from "../../lib/format.ts";
import { useAction } from "../domains/useAction.ts";
import { AskForm } from "./AskForm.tsx";
import { Tested } from "./OldTrustCard.tsx";

/** What WHMCS says itself of what its clients owe and have (ADR-0070, decision 8). */
export function OldWordsCard({
  words: w,
  day,
  from,
  canManage,
  onChange,
}: {
  words?: OldWords;
  /** Of the dump. */
  day?: Timestamp;
  /** The addresses from which this server asks. */
  from: string[];
  canManage: boolean;
  onChange: () => Promise<unknown>;
}) {
  const client = createClient(OldBillingService, useTransport());
  const stop = useAction(onChange);
  const [again, setAgain] = useState(false);
  const wrong = w?.same ? w.same.all - w.same.good : 0;
  return (
    <Card
      title="What WHMCS says itself"
      description="Innkeeper can ask your WHMCS for each client: what do they owe, and what credit do they have? Then you see whether that is what it has read of the database. It takes a key that may do nothing else."
    >
      <div className="flex flex-col gap-4">
        {w && (
          <>
            {w.asking && (
              <div className="flex flex-col gap-2">
                <label className="flex flex-col gap-1 text-sm">
                  Asked for {w.asked} of {w.clients} clients at {w.url}
                  <progress className="h-2 w-full accent-primary" max={w.clients} value={w.asked} />
                </label>
                {canManage && (
                  <div>
                    <Button
                      busy={stop.busy === "stop"}
                      onClick={() => void stop.run("stop", () => client.stopAskingOldBilling({}))}
                    >
                      Stop
                    </Button>
                  </div>
                )}
              </div>
            )}
            {stop.error && <Notice tone="danger">{stop.error}</Notice>}
            {w.problem && (
              <Notice tone="warning" title={`It ended after ${w.asked} of ${w.clients} clients`}>
                <p className="break-words">{w.problem}</p>
              </Notice>
            )}
            {w.asked > 0 && w.same && (
              <ul aria-label="What WHMCS says" className="divide-y divide-line">
                <Tested
                  // What was said comes in while the list may be open.
                  key={w.asked}
                  kind={OldOddKind.SAID}
                  wrong={wrong}
                  what="what WHMCS says itself"
                >{`${w.same.good} of ${w.same.all} clients owe and have what WHMCS says`}</Tested>
                {w.gone > 0 && (
                  <li className="py-2 text-sm">
                    {w.gone === 1 ? "1 client is" : `${w.gone} clients are`} not there any more:
                    somebody has deleted them since.
                  </li>
                )}
              </ul>
            )}
            {w.askedAt && (
              <p className="max-w-prose text-fg-muted text-sm">
                Asked at {w.url}, until {formatTime(w.askedAt)}. The key is deleted.
                {wrong > 0 &&
                  day &&
                  ` The dump is of ${formatDate(day)}. What was billed or paid since then differs, too.`}
              </p>
            )}
          </>
        )}
        {canManage &&
          !w?.asking &&
          (!w || again ? (
            <AskForm
              name="Ask WHMCS"
              may="GetClientsDetails"
              hint="It is kept sealed, and deleted as soon as all clients are asked for."
              submit="Ask for each client"
              url={w?.url ?? ""}
              inside={w?.inside ?? false}
              from={from}
              onAsk={(asked) => client.askOldBilling(asked)}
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
