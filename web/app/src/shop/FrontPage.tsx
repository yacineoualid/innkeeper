// SPDX-License-Identifier: AGPL-3.0-only

import type { Goods, Offer, ReadShopfrontResponse } from "@innkeeper/api";
import { buttonClasses } from "@innkeeper/ui";
import { useEffect } from "react";
import { moneyText } from "../lib/money.ts";
import { domainWords } from "./domainWords.ts";
import { at } from "./parts.tsx";
import {
  type Language,
  lessMailAtFirst,
  perPeriod,
  shopWords,
  whatIsIn,
  whatResellersGet,
} from "./words.ts";

/** What is on sale, with all that it costs (ADR-0051, decision 2). */
export function FrontPage({
  front,
  language,
}: {
  front: ReadShopfrontResponse;
  language: Language;
}) {
  const w = shopWords[language];
  const d = domainWords[language];
  useEffect(() => {
    document.title = `${w.title} – ${front.host}`;
  }, [w, front.host]);
  return (
    <>
      <h1 className="text-3xl font-semibold tracking-tight">{w.title}</h1>
      {front.goods.length === 0 && <p className="text-fg-muted">{w.nothing}</p>}
      {front.domains && front.goods.some((g) => g.site) && (
        <section
          aria-labelledby="own"
          className="flex flex-wrap items-center justify-between gap-x-6 gap-y-4 rounded-xl border border-line bg-surface p-6"
        >
          <div className="flex min-w-0 flex-1 basis-64 flex-col gap-1">
            <h2 id="own" className="text-xl font-semibold">
              {d.own}
            </h2>
            <p className="text-fg-muted">{d.ownText}</p>
          </div>
          <a
            href={at("/store/domains", language)}
            className={buttonClasses({ variant: "secondary" })}
          >
            {d.toFind}
          </a>
        </section>
      )}
      <ul className="grid gap-6 sm:grid-cols-2 lg:grid-cols-3">
        {front.goods.map((g) => (
          <Item key={g.productId} goods={g} language={language} />
        ))}
      </ul>
    </>
  );
}

function Item({ goods: g, language }: { goods: Goods; language: Language }) {
  const w = shopWords[language];
  const inIt = g.reselling ? whatResellersGet(language, g.reselling) : whatIsIn(language, g.limits);
  return (
    <li className="flex flex-col gap-4 rounded-xl border border-line bg-surface p-6 shadow-xs">
      <h2 className="text-xl font-semibold break-words">{g.name}</h2>
      {g.description && <p className="break-words whitespace-pre-line">{g.description}</p>}
      {inIt.length > 0 && (
        <ul className="list-disc ps-5 text-sm">
          {inIt.map((t) => (
            <li key={t}>{t}</li>
          ))}
        </ul>
      )}
      {lessMailAtFirst(g.limits) && <p className="text-xs text-fg-muted">{w.mailAtFirst}</p>}
      <ul className="mt-auto flex flex-col gap-2">
        {g.offers.map((o) => (
          <li key={o.priceId}>
            <PriceOf offer={o} language={language} />
          </li>
        ))}
      </ul>
      <a
        href={at(`/store/order/${g.productId}`, language)}
        aria-label={w.orderTitle(g.name)}
        className={buttonClasses({ variant: "primary" })}
      >
        {w.order}
      </a>
    </li>
  );
}

/** A price with all that belongs to it: how often, by the month, and the fee next to it. */
function PriceOf({ offer: o, language }: { offer: Offer; language: Language }) {
  const w = shopWords[language];
  if (!o.each) return null;
  const more = [
    o.fee && w.once(moneyText(o.fee, language)),
    o.byTheMonth && w.byMonth(moneyText(o.byTheMonth, language)),
  ].filter(Boolean);
  return (
    <>
      <span className="text-lg font-semibold">{moneyText(o.each, language)}</span>{" "}
      {perPeriod(language, o.period)}
      {more.length > 0 && <span className="text-sm text-fg-muted">, {more.join(", ")}</span>}
    </>
  );
}
