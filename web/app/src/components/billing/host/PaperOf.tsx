// SPDX-License-Identifier: AGPL-3.0-only

import {
  type InvoiceDetails,
  InvoiceKind,
  InvoiceState,
  type Money,
  type Party,
} from "@innkeeper/api";
import { PaperSheet } from "@innkeeper/ui";
import type { ReactNode } from "react";
import { paperName } from "../../../lib/billing.ts";
import { formatDate } from "../../../lib/format.ts";
import { moneyText } from "../../../lib/money.ts";
import { countryName, lineRate, onTop, rateText, taxText } from "../../../lib/taxes.ts";

const kinds: Record<InvoiceKind, string> = {
  [InvoiceKind.UNSPECIFIED]: "",
  [InvoiceKind.INVOICE]: "Bill",
  [InvoiceKind.CREDIT_NOTE]: "Credit note",
  [InvoiceKind.OPENING]: "Open from before",
};

/** A bill or a credit note as the paper that it is, for whoever wrote it and for whoever got it (ADR-0084). */
export function PaperOf({ details: d }: { details: InvoiceDetails }) {
  const i = d.invoice;
  const credit = i?.kind === InvoiceKind.CREDIT_NOTE;
  // What another program wrote has its taxes there (ADR-0071).
  const before = i?.kind === InvoiceKind.OPENING;
  const seller = d.parties?.seller;
  const facts: (readonly [string, ReactNode])[] = [
    ["Date", i?.issuedOn && formatDate(i.issuedOn)],
    ["To be paid by", i?.dueOn && formatDate(i.dueOn)],
    ["Reference", i?.reference && <span className="font-mono">{i.reference}</span>],
    ["For the bill", i?.correctsNumber],
  ];
  return (
    <PaperSheet label={i ? paperName(i) : "Bill"}>
      <div className="flex flex-wrap justify-between gap-x-6 gap-y-2">
        <p className="min-w-0 text-lg font-semibold [overflow-wrap:anywhere]">
          {seller?.tradeName || seller?.name || "Nobody yet"}
        </p>
        <p className="text-end">
          <span className="block text-xl font-semibold">{kinds[i?.kind ?? 0]}</span>{" "}
          <span className="text-fg-muted">{i?.number || "A draft"}</span>
        </p>
      </div>
      {before && (
        <p>
          This is what was still to be paid of the bill {i?.number}, which was written before this
          panel was there. It is no new bill: that one has the taxes.
        </p>
      )}
      <div className="flex flex-wrap gap-x-14 gap-y-5">
        <Address title="To" party={d.parties?.buyer} />
        <dl className="grid h-fit grid-cols-[max-content_minmax(0,1fr)] gap-x-5 gap-y-1">
          {facts.map(
            ([name, value]) =>
              value && (
                <div key={name} className="contents">
                  <dt className="text-fg-muted">{name}</dt>
                  <dd className="[overflow-wrap:anywhere]">{value}</dd>
                </div>
              ),
          )}
        </dl>
      </div>
      <div className="overflow-x-auto">
        <table className="w-full">
          <thead>
            <tr className="text-fg-muted">
              <th scope="col" className="py-1.5 pe-4 text-start font-medium">
                {credit ? "What it takes back" : "For"}
              </th>
              {!before && (
                <>
                  <th scope="col" className="py-1.5 pe-4 text-end font-medium whitespace-nowrap">
                    How many
                  </th>
                  <th scope="col" className="py-1.5 pe-4 text-end font-medium">
                    Tax
                  </th>
                </>
              )}
              <th scope="col" className="py-1.5 text-end font-medium whitespace-nowrap">
                {before ? "Open" : "Without tax"}
              </th>
            </tr>
          </thead>
          <tbody className="divide-y divide-line border-y border-line">
            {d.lines.map((l, n) => (
              // biome-ignore lint/suspicious/noArrayIndexKey: the lines of a bill stay where they are
              <tr key={n} className="align-top">
                <td className="py-2.5 pe-4">
                  <span className="[overflow-wrap:anywhere]">{l.description}</span>
                  {l.from && l.to && (
                    <span className="block text-fg-muted">
                      {formatDate(l.from)} to {formatDate(l.to)}
                    </span>
                  )}
                </td>
                {!before && (
                  <>
                    <td className="py-2.5 pe-4 text-end tabular-nums">{l.quantity}</td>
                    <td className="py-2.5 pe-4 text-end tabular-nums">
                      {lineRate(d.taxes[l.tax - 1])}
                    </td>
                  </>
                )}
                <td className="py-2.5 text-end whitespace-nowrap tabular-nums">
                  {l.net && moneyText(l.net)}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      <dl className="ms-auto grid grid-cols-[1fr_max-content] gap-x-6 gap-y-1">
        {!before && <Sum label="Without tax" amount={i?.net} />}
        {d.taxes.flatMap((t) =>
          t.places.map((p) => (
            <Sum
              key={`${p.place}${p.rate}${t.net?.units}`}
              label={`${p.place} ${p.rate}% on ${p.on && moneyText(p.on)}`}
              amount={p.amount}
            />
          )),
        )}
        {d.taxes.map((t) =>
          t.tax && t.amount && t.amount.units > 0n && t.places.length === 0 ? (
            <Sum
              key={`${t.tax.country}${t.tax.rate}${t.tax.name}`}
              label={`${rateText(t.tax.rate)} ${t.tax.name} on ${t.net && moneyText(t.net)}`}
              amount={t.amount}
            />
          ) : null,
        )}
        <Sum label={credit ? "Taken back" : "To pay"} amount={i?.gross} strong />
        {i && i.state !== InvoiceState.DRAFT && !credit && i.owed?.units !== i.gross?.units && (
          <Sum label="Still owed" amount={i.owed} />
        )}
      </dl>
      {d.homeTax && (
        <p className="text-fg-muted">
          The tax is {moneyText(d.homeTax)}, at the rate {d.homeRate} of the European Central Bank
          {d.homeRateOn && ` of ${formatDate(d.homeRateOn)}`}.
        </p>
      )}
      {d.taxes.map((t) =>
        t.tax && t.amount?.units === 0n && !onTop(t.tax) ? (
          <p key={t.tax.kind} className="text-fg-muted">
            {d.parties?.exemptNote || taxText(t.tax)}
          </p>
        ) : null,
      )}
      {d.note && <p className="whitespace-pre-line">{d.note}</p>}
      {seller && (
        <p className="border-t border-line pt-3.5 text-fg-muted [overflow-wrap:anywhere]">
          {sellerLine(seller)}
        </p>
      )}
    </PaperSheet>
  );
}

const place = (p: Party) =>
  [p.address?.postcode, p.address?.city, p.address?.region].filter(Boolean).join(" ");

/** Who sells, as it stands at the foot of a letter. */
function sellerLine(p: Party): string {
  const a = p.address;
  return [
    [p.name, ...(a?.lines ?? []), place(p), a && countryName(a.country)].filter(Boolean).join(", "),
    p.taxNumber && `Tax number ${p.taxNumber}`,
    p.bank?.number && `Account ${p.bank.number}`,
  ]
    .filter(Boolean)
    .join(" · ");
}

function Sum({ label, amount, strong }: { label: string; amount?: Money; strong?: boolean }) {
  return (
    <>
      <dt className={strong ? "text-base font-semibold" : "text-fg-muted"}>{label}</dt>
      <dd className={`text-end tabular-nums ${strong ? "text-base font-semibold" : ""}`}>
        {amount && moneyText(amount)}
      </dd>
    </>
  );
}

function Address({ title, party: p }: { title: string; party?: Party }) {
  const a = p?.address;
  return (
    <div className="min-w-0 [overflow-wrap:anywhere]">
      <p className="text-fg-muted">{title}</p>
      {p ? (
        <>
          <p className="font-semibold">{p.name}</p>
          {p.tradeName && <p>{p.tradeName}</p>}
          {a?.lines.map((l) => (
            <p key={l}>{l}</p>
          ))}
          <p>{place(p)}</p>
          <p>{a && countryName(a.country)}</p>
          {p.taxNumber && <p>Tax number {p.taxNumber}</p>}
        </>
      ) : (
        <p>Not known yet</p>
      )}
    </div>
  );
}
