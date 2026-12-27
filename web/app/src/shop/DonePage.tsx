// SPDX-License-Identifier: AGPL-3.0-only

import { timestampDate } from "@bufbuild/protobuf/wkt";
import { OrderState, type PlacedOrder } from "@innkeeper/api";
import { buttonClasses, Notice } from "@innkeeper/ui";
import { useCallback, useEffect, useRef, useState } from "react";
import { PayCodePicture } from "../components/billing/PayCodePicture.tsx";
import { errorMessage } from "../lib/errors.ts";
import { moneyText } from "../lib/money.ts";
import { at, isNotFound, NotHere, type ShopClient } from "./ShopApp.tsx";
import { type Language, shopWords } from "./words.ts";

/** How long to wait before asking again whether it was paid, and how often. */
const AGAIN = 1500;
const TIMES = 8;

/**
 * How an order goes on (ADR-0051, decision 18). Its address works in any browser, as banking
 * apps come back to another one than they left.
 */
export function DonePage({
  client,
  token,
  language,
  back,
  again = AGAIN,
}: {
  client: ShopClient;
  token: string;
  language: Language;
  /** The payment service sent them back, after their bank or its own page. */
  back: boolean;
  again?: number;
}) {
  const w = shopWords[language];
  const [order, setOrder] = useState<PlacedOrder>();
  const [error, setError] = useState<unknown>();
  const [checking, setChecking] = useState(true);

  const ask = useCallback(async () => {
    try {
      for (let i = 0; ; i++) {
        const { order: o } = await client.finishOrder({ token });
        setOrder(o);
        // One that was just paid is known in a moment.
        if (o?.state !== OrderState.OPEN || o.refusal || i === (back ? TIMES : 2)) return;
        await new Promise((resolve) => setTimeout(resolve, again));
      }
    } catch (e) {
      setError(e);
    } finally {
      setChecking(false);
    }
  }, [client, token, back, again]);
  const began = useRef(false);
  useEffect(() => {
    if (began.current) return;
    began.current = true;
    // What the payment service added to the address is of no use to anybody.
    if (back) history.replaceState(null, "", at(location.pathname, language));
    void ask();
  }, [ask, back, language]);
  useEffect(() => {
    if (order) document.title = `${w.number(order.number)} – ${order.host}`;
  }, [order, w]);

  if (isNotFound(error)) return <NotHere language={language} />;
  if (error) return <Notice tone="danger">{errorMessage(error)}</Notice>;
  if (checking || !order) return <p role="status">{w.checking}</p>;
  const { title, text } = w.done[order.state];
  const over = [OrderState.OPEN, OrderState.LAPSED, OrderState.DROPPED].includes(order.state);
  return (
    <div className="flex max-w-2xl flex-col gap-6">
      <div className="flex flex-col gap-2">
        <p className="text-fg-muted">{w.number(order.number)}</p>
        <h1 className="text-3xl font-semibold tracking-tight">{title}</h1>
        <p role="status">{text(order.host)}</p>
        {order.state === OrderState.OPEN && order.refusal && (
          <p className="text-fg-muted">{order.refusal}</p>
        )}
      </div>
      <p>
        {order.productName}
        {order.gross && `, ${moneyText(order.gross, language)}`}
      </p>
      {order.trial && <Notice tone="warning">{w.trial}</Notice>}
      {order.state === OrderState.WAITING && <Transfer order={order} language={language} />}
      {over && (
        <p>
          <a href={at("/store", language)} className={buttonClasses({ variant: "primary" })}>
            {w.again}
          </a>
        </p>
      )}
    </div>
  );
}

// As the emails write them.
const dates: Record<Language, string> = { en: "en-GB", de: "de" };

/** To whom the money goes, how much, by when, and what to write on it. */
function Transfer({ order: o, language }: { order: PlacedOrder; language: Language }) {
  const w = shopWords[language];
  const rows: [string, string | undefined][] = [
    [w.to, o.bank?.holder || o.host],
    [w.account, inFours(o.bank?.number ?? "")],
    [w.code, o.bank?.bankCode],
    [w.bank, o.bank?.bankName],
    [w.amount, o.gross && moneyText(o.gross, language)],
    [w.reference, o.reference || o.invoiceNumber],
    [
      w.by,
      o.payBy && timestampDate(o.payBy).toLocaleDateString(dates[language], { dateStyle: "long" }),
    ],
  ];
  return (
    <div className="flex flex-col gap-6 rounded-xl border border-line bg-surface p-6">
      <dl className="grid grid-cols-[auto_1fr] gap-x-6 gap-y-2">
        {rows.map(
          ([name, value]) =>
            value && (
              <div key={name} className="col-span-2 grid grid-cols-subgrid">
                <dt className="text-fg-muted">{name}</dt>
                <dd className="font-medium break-words">{value}</dd>
              </div>
            ),
        )}
      </dl>
      {o.code && (
        <div className="flex flex-col gap-2">
          <p className="text-sm">{w.scan}</p>
          <PayCodePicture code={o.code} label={w.scan} />
        </div>
      )}
    </div>
  );
}

/** An IBAN as banks print it. */
const inFours = (iban: string) =>
  /^[A-Z]{2}\d{2}/.test(iban) ? (iban.match(/.{1,4}/g) ?? []).join(" ") : iban;
