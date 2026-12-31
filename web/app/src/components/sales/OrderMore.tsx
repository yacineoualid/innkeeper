// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import {
  AgainService,
  type Goods,
  type OrderAgainResponse,
  type ReadShopfrontResponse,
  SiteBegins,
} from "@innkeeper/api";
import { ChoiceGroup, Notice, PageHead } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { sentence } from "../../lib/format.ts";
import { domainWords } from "../../shop/domainWords.ts";
import { beginsWith, isBadDomain, Periods, SiteWish, Sum, VoucherPart } from "../../shop/parts.tsx";
import { type Language, shopWords, whatIsIn, whatResellersGet } from "../../shop/words.ts";
import { OrderIt, PAUSE, Placed, useOrdering } from "./ordering.tsx";

/**
 * Has a customer order something more (ADR-0051, decision 33): the list, the prices and the words
 * of the shop, in the language in which they get their bills.
 */
export function OrderMore({
  customerId,
  product,
  pause = PAUSE,
}: {
  customerId: string;
  /** What they chose already. */
  product?: string;
  pause?: number;
}) {
  const { data, error } = useQuery(AgainService.method.listGoods, { customerId });
  const [placed, setPlaced] = useState<OrderAgainResponse>();
  if (error) return <Notice tone="danger">{errorMessage(error)}</Notice>;
  if (!data?.shop) return <p className="text-fg-muted">Loading…</p>;
  const { shop } = data;
  const language: Language = shop.language === "de" ? "de" : "en";
  const w = shopWords[language];
  const goods = shop.goods.find((g) => g.productId === product) ?? shop.goods[0];
  return (
    <div lang={language} className="flex flex-col gap-6">
      <div className="flex flex-col gap-2">
        <PageHead title={w.more.title}>{goods && w.more.intro(shop.host)}</PageHead>
        {data.domains && !placed && (
          <p>
            <Link
              to="/panel/order"
              search={{ customer: customerId, what: "domain" }}
              className="underline underline-offset-4"
            >
              {domainWords[language].title}
            </Link>
          </p>
        )}
      </div>
      {placed ? (
        <Placed
          customerId={customerId}
          placed={placed}
          language={language}
          another={w.more.another}
          onAnother={() => setPlaced(undefined)}
        />
      ) : data.problem ? (
        <Notice tone="warning">{sentence(data.problem)}</Notice>
      ) : !shop.open || !goods ? (
        <p>{w.nothing}</p>
      ) : (
        <Order
          customerId={customerId}
          shop={shop}
          first={goods}
          language={language}
          pause={pause}
          onPlaced={setPlaced}
        />
      )}
    </div>
  );
}

function Order({
  customerId,
  shop,
  first,
  language,
  pause,
  onPlaced,
}: {
  customerId: string;
  shop: ReadShopfrontResponse;
  first: Goods;
  language: Language;
  pause: number;
  onPlaced: (placed: OrderAgainResponse) => void;
}) {
  const w = shopWords[language];
  const [productId, setProductId] = useState(first.productId);
  const [chosen, setChosen] = useState("");
  const [begins, setBegins] = useState(beginsWith(first));
  const [domain, setDomain] = useState("");
  const [code, setCode] = useState("");
  const [voucher, setVoucher] = useState("");
  const goods = shop.goods.find((g) => g.productId === productId) ?? first;
  const priceId = goods.offers.some((o) => o.priceId === chosen)
    ? chosen
    : (goods.offers[0]?.priceId ?? "");
  const ordering = useOrdering({
    customerId,
    what: `${priceId} ${voucher}`,
    asks: { priceId, voucher },
    more: () => ({
      begins: goods.site ? begins : SiteBegins.UNSPECIFIED,
      domain: goods.site ? domain.trim() : "",
    }),
    isBad: isBadDomain(domain),
    language,
    pause,
    onPlaced,
  });
  const { quote, asking } = ordering;

  return (
    <form
      ref={ordering.form}
      onSubmit={ordering.submit}
      noValidate
      aria-label={w.more.title}
      className="grid items-start gap-8 lg:grid-cols-[minmax(0,1fr)_20rem]"
    >
      <div className="flex min-w-0 flex-col gap-8">
        <ChoiceGroup
          legend={w.more.what}
          name="goods"
          value={goods.productId}
          onChange={(id) => {
            const next = shop.goods.find((g) => g.productId === id);
            setProductId(id);
            if (next) setBegins(beginsWith(next));
          }}
          choices={shop.goods.map((g) => ({
            value: g.productId,
            label: g.name,
            hint: [
              g.description,
              (g.reselling
                ? whatResellersGet(language, g.reselling)
                : whatIsIn(language, g.limits)
              ).join(", "),
            ]
              .filter(Boolean)
              .join(" "),
          }))}
        />
        <Periods goods={goods} value={priceId} onChange={setChosen} language={language} />
        <SiteWish
          goods={goods}
          begins={begins}
          onBegins={setBegins}
          domain={domain}
          onDomain={setDomain}
          bad={ordering.tried && isBadDomain(domain)}
          language={language}
        />
        <VoucherPart
          code={code}
          onCode={setCode}
          onUse={() => setVoucher(code.trim())}
          onAway={() => {
            setCode("");
            setVoucher("");
          }}
          used={voucher}
          quote={asking ? undefined : quote}
          language={language}
        />
        <OrderIt ordering={ordering} language={language} />
      </div>
      <Sum quote={quote} asking={asking} language={language} />
    </form>
  );
}
