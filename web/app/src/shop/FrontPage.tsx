// SPDX-License-Identifier: AGPL-3.0-only

import type { Goods, Offer, Period, ReadShopfrontResponse } from "@innkeeper/api";
import { Button, buttonClasses, SegmentedControl } from "@innkeeper/ui";
import { ArrowLeftRight, Check, History, Lock, PanelTop } from "lucide-react";
import { type FormEvent, useEffect, useState } from "react";
import { at } from "../lib/frontWords.ts";
import { moneyText } from "../lib/money.ts";
import { nameIn } from "./parts.tsx";
import {
  type Language,
  lessMailAtFirst,
  periodNames,
  perPeriod,
  shopWords,
  whatIsIn,
  whatResellersGet,
} from "./words.ts";

const nameOf = (p: Period) => Object.entries(periodNames).find(([, v]) => v === p)?.[0] ?? "";

/** What is on sale, with all that it costs (ADR-0051, decision 2, and ADR-0086). */
export function FrontPage({
  front,
  language,
  leave = (url) => location.assign(url),
}: {
  front: ReadShopfrontResponse;
  language: Language;
  /** Goes to another page. */
  leave?: (url: string) => void;
}) {
  const w = shopWords[language];
  const sites = front.goods.filter((g) => g.site);
  const title = sites.length > 0 ? w.place : w.title;
  // The ones between which somebody can choose.
  const periods = [...new Set(front.goods.flatMap((g) => g.offers.map((o) => o.period)))]
    .filter((p) => w.oftens[p])
    .sort((a, b) => a - b);
  const [chosen, setChosen] = useState<Period>();
  const often = chosen ?? periods[0];
  useEffect(() => {
    document.title = `${title} – ${front.host}`;
  }, [title, front.host]);
  return (
    <>
      <div className="flex flex-wrap items-end justify-between gap-x-8 gap-y-4">
        <div className="flex flex-col gap-2">
          <h1 className="text-3xl leading-tight font-semibold tracking-tight sm:text-5xl sm:tracking-tighter">
            {title}
          </h1>
          {sites.length > 0 && <p className="text-fg-muted sm:text-lg">{w.placeText}</p>}
        </div>
        {periods.length > 1 && (
          <SegmentedControl
            legend={w.often}
            hideLegend
            name="often"
            value={String(often)}
            onChange={(p) => setChosen(Number(p))}
            options={periods.map((p) => ({ value: String(p), label: w.oftens[p] ?? "" }))}
          />
        )}
      </div>
      {front.goods.length === 0 && <p className="text-fg-muted">{w.nothing}</p>}
      <ul className="grid gap-5 sm:grid-cols-[repeat(auto-fit,minmax(17rem,1fr))] lg:[&>li]:max-w-md">
        {front.goods.map((g) => (
          <Item key={g.productId} goods={g} often={often} language={language} />
        ))}
      </ul>
      {front.domains && sites.length > 0 && (
        <NameBand front={front} language={language} leave={leave} />
      )}
      {sites.length > 0 && <WithEach front={front} sites={sites} language={language} />}
    </>
  );
}

function Item({ goods: g, often, language }: { goods: Goods; often?: Period; language: Language }) {
  const w = shopWords[language];
  const inIt = g.reselling ? whatResellersGet(language, g.reselling) : whatIsIn(language, g.limits);
  // What is not sold for that long keeps its own price.
  const offer = g.offers.find((o) => o.period === often) ?? g.offers[0];
  const period = g.offers.length > 1 && offer ? `&period=${nameOf(offer.period)}` : "";
  return (
    <li className="flex flex-col gap-4 rounded-2xl border border-line bg-surface p-6.5">
      <div className="flex flex-col gap-1">
        <h2 className="text-xl font-semibold tracking-tight break-words">{g.name}</h2>
        {g.description && (
          <p className="text-sm break-words whitespace-pre-line text-fg-muted">{g.description}</p>
        )}
      </div>
      {offer && <PriceOf offer={offer} language={language} />}
      {inIt.length > 0 && (
        <ul className="flex flex-col gap-2.5 text-sm">
          {inIt.map((t) => (
            <li key={t} className="flex gap-3">
              <Check
                aria-hidden
                size={16}
                strokeWidth={2.6}
                className="mt-0.5 shrink-0 text-success-fg"
              />
              {t}
            </li>
          ))}
        </ul>
      )}
      {lessMailAtFirst(g.limits) && <p className="text-xs text-fg-muted">{w.mailAtFirst}</p>}
      <a
        href={`${at(`/store/order/${g.productId}`, language)}${period}`}
        className={`${buttonClasses({ variant: "primary", size: "lg" })} mt-auto w-full text-center`}
      >
        {w.orderTitle(g.name)}
      </a>
    </li>
  );
}

/** A price with all that belongs to it: how often, the tax, the fee next to it, and what it is by the month. */
function PriceOf({ offer: o, language }: { offer: Offer; language: Language }) {
  const w = shopWords[language];
  if (!o.each) return null;
  const more = [
    o.taxed && w.taxIn,
    o.fee && w.once(moneyText(o.fee, language)),
    o.byTheMonth && w.byMonth(moneyText(o.byTheMonth, language)),
  ].filter(Boolean);
  return (
    <p>
      <span className="text-4xl leading-none font-semibold tracking-tighter">
        {moneyText(o.each, language)}
      </span>{" "}
      <span>{perPeriod(language, o.period)}</span>
      {more.length > 0 && (
        <span className="mt-1.5 block text-sm text-fg-muted">{more.join(" · ")}</span>
      )}
    </p>
  );
}

/** A name for the site, looked for from here. The name goes behind a #, which no browser sends. */
function NameBand({
  front,
  language,
  leave,
}: {
  front: ReadShopfrontResponse;
  language: Language;
  leave: (url: string) => void;
}) {
  const w = shopWords[language];
  const [name, setName] = useState("");
  function look(event: FormEvent) {
    event.preventDefault();
    leave(nameIn(language, name.trim()));
  }
  return (
    <section
      aria-labelledby="free"
      className="flex flex-wrap items-center gap-x-10 gap-y-4 rounded-2xl bg-primary-soft p-6.5"
    >
      <div className="flex flex-1 basis-72 flex-col gap-1">
        <h2 id="free" className="text-lg font-semibold tracking-tight sm:text-xl">
          {w.free}
        </h2>
        <p className="text-sm">
          {w.freeText(front.domainFrom && moneyText(front.domainFrom, language))}
        </p>
      </div>
      <form onSubmit={look} className="flex min-w-0 flex-[1.6] basis-full gap-2.5 sm:basis-72">
        <input
          aria-label={w.freeField}
          placeholder={language === "de" ? "meine-baeckerei" : "my-bakery"}
          autoCapitalize="none"
          autoComplete="off"
          spellCheck={false}
          inputMode="url"
          enterKeyHint="search"
          maxLength={253}
          value={name}
          onChange={(e) => setName(e.target.value)}
          className="min-h-12 min-w-0 flex-1 rounded-lg border border-line-strong bg-surface px-4 outline-none placeholder:text-fg-muted focus-visible:ring-2 focus-visible:ring-focus"
        />
        <Button type="submit" variant="primary" size="lg">
          {w.look}
        </Button>
      </form>
    </section>
  );
}

/** What goes with every site that is sold here, as far as that is so. */
function WithEach({
  front,
  sites,
  language,
}: {
  front: ReadShopfrontResponse;
  sites: Goods[];
  language: Language;
}) {
  const w = shopWords[language];
  const all = (
    [
      ["bring", sites.every((g) => g.bring), ArrowLeftRight],
      ["safe", true, Lock],
      ["wordPress", sites.every((g) => g.wordPress), PanelTop],
      ["copies", front.nightlyCopies, History],
    ] as const
  ).filter(([, is]) => is);
  return (
    <section aria-labelledby="with-each" className="flex flex-col gap-4">
      <h2 id="with-each" className="text-lg font-semibold tracking-tight">
        {w.withEach}
      </h2>
      <ul className="grid gap-5 sm:grid-cols-[repeat(auto-fit,minmax(14rem,1fr))]">
        {all.map(([id, , Icon]) => (
          <li key={id} className="flex gap-3.5">
            <span
              aria-hidden
              className="grid h-11 w-9.5 shrink-0 place-items-center rounded-t-full rounded-b-md bg-primary-soft pt-0.5 text-primary-fg"
            >
              <Icon size={17} />
            </span>
            <span className="flex min-w-0 flex-col">
              <strong className="text-sm font-semibold">{w.each[id].title}</strong>
              <span className="text-sm text-fg-muted">{w.each[id].text}</span>
            </span>
          </li>
        ))}
      </ul>
    </section>
  );
}
