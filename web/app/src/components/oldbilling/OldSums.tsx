// SPDX-License-Identifier: AGPL-3.0-only

import type { OldBook, OldReason, OldTotal } from "@innkeeper/api";
import { Button, Card } from "@innkeeper/ui";
import { oldAmount, oldDifference, oldMinus, oldReasons } from "../../lib/oldBilling.ts";
import { Fact } from "../numbers/Table.tsx";

/** What is owed, what credit there is, and a year of bills by both programs. */
export function OldSums({ book, onShow }: { book: OldBook; onShow: (reason: OldReason) => void }) {
  if (book.totals.length === 0) return null;
  return (
    <Card
      title="The money"
      description="What clients owe and have on the day of the dump, and what will be billed in the twelve months after it, if everybody pays on time: by WHMCS, and by Innkeeper with the prices that they have there."
    >
      <div className="flex flex-col divide-y divide-line">
        {book.totals.map((t) => (
          <Total key={t.currency} total={t} onShow={onShow} />
        ))}
      </div>
    </Card>
  );
}

const whose = (n: number) => (n === 1 ? "1 client" : `${n} clients`);

function Total({ total: t, onShow }: { total: OldTotal; onShow: (reason: OldReason) => void }) {
  const amount = (text: string) => oldAmount(text, t.currency);
  const known = t.yearThere !== "";
  return (
    <section
      aria-label={`In ${t.currency || "no currency"}`}
      className="flex flex-col gap-4 py-4 first:pt-0 last:pb-0"
    >
      <dl className="flex flex-wrap gap-x-10 gap-y-4">
        <Fact name={`Owed now, of ${t.bills === 1 ? "1 bill" : `${t.bills} bills`}`}>
          {amount(t.owed)}
        </Fact>
        <Fact name="Credit">{amount(t.credit)}</Fact>
        {Number(t.held) !== 0 && (
          <Fact name="On its way, or collected by others">{amount(t.held)}</Fact>
        )}
        {known && <Fact name="A year with WHMCS">{amount(t.yearThere)}</Fact>}
        {known && <Fact name="A year with Innkeeper">{amount(t.yearHere)}</Fact>}
      </dl>
      {known && t.differences.length === 0 && (
        <p>Both sums are the same for each of the {t.agree} clients.</p>
      )}
      {known && t.differences.length > 0 && (
        <div className="flex flex-col gap-2">
          <p>
            They are the same for {t.agree} clients. For the others, it is{" "}
            {oldDifference(oldMinus(t.yearHere, t.yearThere), t.currency)} in all, and these are the
            reasons:
          </p>
          <ul
            aria-label={`Why they differ, in ${t.currency}`}
            className="divide-y divide-line text-sm"
          >
            {t.differences.map((d) => (
              <li key={d.reason} className="flex flex-wrap items-center gap-x-6 gap-y-2 py-2">
                <div className="min-w-0 flex-1 basis-64">
                  <p className="font-medium">
                    {oldReasons[d.reason].label}: {oldDifference(d.amount, t.currency)}
                  </p>
                  <p className="text-fg-muted">{oldReasons[d.reason].text}</p>
                </div>
                <Button
                  size="sm"
                  aria-label={`${whose(d.clients)}: ${oldReasons[d.reason].label}, ${t.currency}`}
                  onClick={() => onShow(d.reason)}
                >
                  {whose(d.clients)}
                </Button>
              </li>
            ))}
          </ul>
        </div>
      )}
    </section>
  );
}
