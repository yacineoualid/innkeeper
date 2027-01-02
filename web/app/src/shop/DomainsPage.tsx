// SPDX-License-Identifier: AGPL-3.0-only

import type {
  FoundDomain,
  ListDomainPricesResponse,
  Offer,
  ReadShopfrontResponse,
} from "@innkeeper/api";
import { buttonClasses, Notice } from "@innkeeper/ui";
import { useEffect, useRef, useState } from "react";
import { errorMessage } from "../lib/errors.ts";
import { moneyText } from "../lib/money.ts";
import { Finder, Ideas } from "./DomainParts.tsx";
import { domainWords } from "./domainWords.ts";
import { orderOf } from "./parts.tsx";
import { NotHere, type ShopClient } from "./ShopApp.tsx";
import { type Language, perPeriod } from "./words.ts";

/** Finding a domain, and what all of them cost (ADR-0053, decisions 9 and 10). */
export function DomainsPage({
  client,
  front,
  wanted = "",
  language,
}: {
  client: ShopClient;
  front: ReadShopfrontResponse;
  /** The name that they entered on the page before. */
  wanted?: string;
  language: Language;
}) {
  const w = domainWords[language];
  const [chosen, setChosen] = useState<FoundDomain>();
  const [prices, setPrices] = useState<ListDomainPricesResponse>();
  const [error, setError] = useState<string>();
  const goods = front.goods.filter((g) => g.site);
  const next = useRef<HTMLHeadingElement>(null);
  useEffect(() => {
    document.title = `${w.own} – ${front.host}`;
  }, [w, front.host]);
  useEffect(() => {
    client.listDomainPrices({ language }).then(setPrices, (e) => setError(errorMessage(e)));
  }, [client, language]);
  useEffect(() => {
    if (chosen) next.current?.focus();
  }, [chosen]);
  if (!front.domains || goods.length === 0) return <NotHere language={language} />;
  const registrars = [...new Map(prices?.prices.map((p) => [p.registrar, p.agreementUrl]))];
  return (
    <div className="flex max-w-3xl flex-col gap-10">
      <div className="flex flex-col gap-6">
        <div className="flex flex-col gap-1">
          <h1 className="text-3xl leading-tight font-semibold tracking-tight sm:text-4xl">
            {w.own}
          </h1>
          <p className="text-fg-muted sm:text-lg">{w.ownText}</p>
        </div>
        <Finder
          find={async (text, page) => (await client.findNames({ text, page, language })).found}
          onChoose={setChosen}
          begins={wanted}
          atOnce={wanted !== ""}
          language={language}
        />
        {front.nameIdeas && (
          <Ideas
            suggest={async (about) => (await client.suggestNames({ about, language })).domains}
            onChoose={setChosen}
            language={language}
          />
        )}
        {chosen && (
          <section
            aria-label={chosen.name}
            className="flex flex-col gap-4 rounded-2xl border border-line bg-surface p-6"
          >
            <h2 ref={next} tabIndex={-1} className="text-lg font-semibold break-words outline-none">
              {w.withWhich(chosen.name)}
            </h2>
            <ul className="flex flex-col gap-3">
              {goods.map((g) => (
                <li key={g.productId} className="flex flex-wrap items-center gap-x-4 gap-y-2">
                  <span className="min-w-0 flex-1 basis-40 break-words">
                    {g.name}
                    {g.offers[0] && <PriceFrom offer={g.offers[0]} language={language} />}
                  </span>
                  <a
                    href={orderOf(g.productId, language, chosen.name)}
                    className={buttonClasses({ variant: "primary" })}
                  >
                    {w.take(g.name)}
                  </a>
                </li>
              ))}
            </ul>
          </section>
        )}
      </div>
      {error && <Notice tone="danger">{error}</Notice>}
      {prices && prices.prices.length > 0 && (
        <section aria-labelledby="prices" className="flex flex-col gap-4">
          <div className="flex flex-col gap-1">
            <h2 id="prices" className="text-xl font-semibold">
              {w.prices}
            </h2>
            <p className="text-fg-muted">{w.pricesText}</p>
          </div>
          <table className="w-full text-left text-sm">
            <thead>
              <tr className="border-b border-line-strong">
                <th scope="col" className="py-2 pe-4 font-medium">
                  {w.ending}
                </th>
                <th scope="col" className="py-2 pe-4 font-medium">
                  {w.year}
                </th>
                <th scope="col" className="py-2 font-medium">
                  {w.back}
                </th>
              </tr>
            </thead>
            <tbody>
              {prices.prices.map((p) => (
                <tr key={p.ending} className="border-b border-line">
                  <th scope="row" className="py-2 pe-4 font-medium">
                    .{p.ending}
                  </th>
                  <td className="py-2 pe-4">{p.each && moneyText(p.each, language)}</td>
                  <td className="py-2">
                    {p.back ? (
                      moneyText(p.back, language)
                    ) : (
                      <span className="text-fg-muted">{w.noBack}</span>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
          <div className="flex flex-col gap-2 text-sm text-fg-muted">
            <p>{w.backText}</p>
            <p>{w.warnText}</p>
            <p>{w.registrar(registrars.map(([name]) => name).join(", "))}</p>
            <p className="flex flex-wrap gap-x-4 gap-y-1">
              {registrars.map(([name, url]) => (
                <Out key={name} href={url}>
                  {registrars.length > 1 ? `${w.agreement}: ${name}` : w.agreement}
                </Out>
              ))}
              <Out href={prices.rightsUrl}>{w.rights}</Out>
            </p>
          </div>
        </section>
      )}
    </div>
  );
}

const Out = ({ href, children }: { href: string; children: string }) => (
  <a href={href} target="_blank" rel="noreferrer" className="underline underline-offset-4">
    {children}
  </a>
);

const PriceFrom = ({ offer: o, language }: { offer: Offer; language: Language }) => (
  <span className="text-sm text-fg-muted">
    , {o.each && moneyText(o.each, language)} {perPeriod(language, o.period)}
  </span>
);
