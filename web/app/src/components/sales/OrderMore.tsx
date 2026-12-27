// SPDX-License-Identifier: AGPL-3.0-only

import { Code, ConnectError, createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  AgainService,
  type ConsentKind,
  type Goods,
  type OrderAgainResponse,
  type ReadShopfrontResponse,
  SiteBegins,
  type Way,
} from "@innkeeper/api";
import { Button, buttonClasses, ChoiceGroup, Notice } from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { type FormEvent, useRef, useState } from "react";
import { newKey } from "../../lib/billing.ts";
import { errorMessage } from "../../lib/errors.ts";
import { sentence } from "../../lib/format.ts";
import { wayName } from "../../lib/ways.ts";
import {
  at,
  beginsWith,
  isBadDomain,
  OrderButton,
  Periods,
  SiteWish,
  Sum,
  type Tick,
  Ticks,
  useQuote,
  VoucherPart,
} from "../../shop/parts.tsx";
import { type Language, shopWords, whatIsIn } from "../../shop/words.ts";

/** How long somebody has to stop typing before the price is asked for. */
const PAUSE = 400;

/**
 * Has a customer order something more (ADR-0051, decision 33): the list, the prices and the words
 * of the shop, in the language in which they get their bills.
 */
export function OrderMore({ customerId, pause = PAUSE }: { customerId: string; pause?: number }) {
  const { data, error } = useQuery(AgainService.method.listGoods, { customerId });
  const [placed, setPlaced] = useState<OrderAgainResponse>();
  if (error) return <Notice tone="danger">{errorMessage(error)}</Notice>;
  if (!data?.shop) return <p className="text-fg-muted">Loading…</p>;
  const { shop } = data;
  const language: Language = shop.language === "de" ? "de" : "en";
  const w = shopWords[language];
  const goods = shop.goods[0];
  return (
    <div lang={language} className="flex flex-col gap-6">
      <div className="flex flex-col gap-1">
        <h1 className="text-2xl font-semibold">{w.more.title}</h1>
        {goods && <p className="text-fg-muted">{w.more.intro(shop.host)}</p>}
      </div>
      {placed ? (
        <Placed
          customerId={customerId}
          placed={placed}
          language={language}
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
  const client = createClient(AgainService, useTransport());
  const queries = useQueryClient();
  const w = shopWords[language];
  const [productId, setProductId] = useState(first.productId);
  const [chosen, setChosen] = useState("");
  const [begins, setBegins] = useState(beginsWith(first));
  const [domain, setDomain] = useState("");
  const [code, setCode] = useState("");
  const [voucher, setVoucher] = useState("");
  const [ticked, setTicked] = useState<Partial<Record<ConsentKind, string>>>({});
  const [tried, setTried] = useState(false);
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState<string>();
  const [way, setWay] = useState<Way>();
  // Two clicks are one order, also if the first answer was lost.
  const key = useRef(newKey());
  const form = useRef<HTMLFormElement>(null);
  const goods = shop.goods.find((g) => g.productId === productId) ?? first;
  const priceId = goods.offers.some((o) => o.priceId === chosen)
    ? chosen
    : (goods.offers[0]?.priceId ?? "");
  const { quote, error, asking, askAgain } = useQuote(
    `${priceId} ${voucher}`,
    async () => {
      const res = await client.quoteAgain({ customerId, priceId, voucher });
      setWay(res.way);
      if (!res.quote) throw new Error("There is no price for this.");
      return res.quote;
    },
    pause,
  );
  const agreed = (c: Tick) => ticked[c.kind] === c.text;

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (busy || !quote) return;
    setTried(true);
    setMessage(undefined);
    if (isBadDomain(domain) || !quote.consents.every(agreed)) {
      setMessage(w.missing);
      requestAnimationFrame(() =>
        form.current?.querySelector<HTMLElement>("[aria-invalid=true]")?.focus(),
      );
      return;
    }
    if (asking) return setMessage(w.otherPrice);
    setBusy(true);
    try {
      const placed = await client.orderAgain({
        customerId,
        key: key.current,
        priceId,
        voucher,
        gross: quote.gross,
        facts: quote.facts,
        consents: quote.consents,
        begins: goods.site ? begins : SiteBegins.UNSPECIFIED,
        domain: goods.site ? domain.trim() : "",
      });
      // What they have, their projects and bills change with it.
      await queries.invalidateQueries();
      onPlaced(placed);
    } catch (e) {
      setMessage(errorMessage(e));
      // It was refused, so the next click is about another order. If there was no answer, it may
      // have been taken.
      if (
        e instanceof ConnectError &&
        ![Code.Unknown, Code.Unavailable, Code.Internal, Code.DeadlineExceeded].includes(e.code)
      ) {
        key.current = newKey();
      }
      askAgain();
      setBusy(false);
    }
  }

  return (
    <form
      ref={form}
      onSubmit={submit}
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
            hint: [g.description, whatIsIn(language, g.limits).join(", ")]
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
          bad={tried && isBadDomain(domain)}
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
        {error && <Notice tone="danger">{error}</Notice>}
        {!quote && !error && <p className="text-fg-muted">{w.loading}</p>}
        {quote && (
          <>
            <p>{way ? w.more.paidWith(wayName(way, language)) : w.more.payIt}</p>
            <Ticks
              quote={quote}
              agreed={agreed}
              onTick={(c, on) =>
                setTicked((all) => ({ ...all, [c.kind]: on ? c.text : undefined }))
              }
              tried={tried}
              language={language}
            />
            <OrderButton quote={quote} asking={asking} busy={busy} language={language}>
              {message && <Notice tone="danger">{message}</Notice>}
            </OrderButton>
          </>
        )}
      </div>
      <Sum quote={quote} asking={asking} language={language} />
    </form>
  );
}

/** What comes after the order. */
function Placed({
  customerId,
  placed: p,
  language,
  onAnother,
}: {
  customerId: string;
  placed: OrderAgainResponse;
  language: Language;
  onAnother: () => void;
}) {
  const w = shopWords[language];
  return (
    <section
      aria-label={w.more.thanks}
      className="flex max-w-2xl flex-col items-start gap-4 rounded-xl border border-line bg-surface p-6"
    >
      <div role="status" className="flex flex-col gap-1">
        <h2 className="text-lg font-semibold">{w.more.thanks}</h2>
        <p className="text-fg-muted">{w.number(p.number)}</p>
      </div>
      <p>
        {w.more.accepted} {p.paying ? w.more.paying : w.more.bill}
      </p>
      <div className="flex flex-wrap gap-3">
        {/* The page of the order is one of the shop's, which are apart from the panel. */}
        <a
          href={at(`/store/done/${p.token}`, language)}
          className={buttonClasses({ variant: "primary" })}
        >
          {w.more.goesOn}
        </a>
        {!p.paying && (
          <Link
            to="/panel/bills/$customerId/$invoiceId"
            params={{ customerId, invoiceId: p.invoiceId }}
            className={buttonClasses({ variant: "secondary" })}
          >
            {w.more.toBill}
          </Link>
        )}
        <Button onClick={onAnother}>{w.more.another}</Button>
      </div>
    </section>
  );
}
