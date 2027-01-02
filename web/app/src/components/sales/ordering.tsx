// SPDX-License-Identifier: AGPL-3.0-only

import type { MessageInitShape } from "@bufbuild/protobuf";
import { Code, ConnectError, createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import {
  AgainService,
  type ConsentKind,
  type DomainWishSchema,
  type OrderAgainResponse,
  type QuoteResponse,
  type SiteBegins,
  type Way,
} from "@innkeeper/api";
import { Button, buttonClasses, Notice } from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { type FormEvent, type RefObject, useRef, useState } from "react";
import { newKey } from "../../lib/billing.ts";
import { errorMessage } from "../../lib/errors.ts";
import { at } from "../../lib/frontWords.ts";
import { wayName } from "../../lib/ways.ts";
import { OrderButton, type Tick, Ticks, useQuote } from "../../shop/parts.tsx";
import { type Language, shopWords } from "../../shop/words.ts";

/** How long somebody has to stop typing before the price is asked for. */
export const PAUSE = 400;

type Wish = MessageInitShape<typeof DomainWishSchema>;

export interface Ordering {
  form: RefObject<HTMLFormElement | null>;
  quote?: QuoteResponse;
  error?: string;
  /** The price is being asked for. */
  asking: boolean;
  /** Somebody clicked on the button, so what is missing is shown. */
  tried: boolean;
  busy: boolean;
  message?: string;
  way?: Way;
  agreed: (c: Tick) => boolean;
  tick: (c: Tick, on: boolean) => void;
  submit: (event: FormEvent) => Promise<void>;
}

/** What each form has with which a customer orders something: the price, the ticks, and the order. */
export function useOrdering({
  customerId,
  what,
  asks,
  more,
  isBad,
  language,
  pause,
  onPlaced,
}: {
  customerId: string;
  /** All that decides about the price. */
  what: string;
  /** What the price is asked for with. */
  asks: { priceId: string; voucher?: string; wish?: Wish };
  /** The rest of the order. */
  more: () => { begins?: SiteBegins; domain?: string; wish?: Wish };
  /** Something is missing in the form. */
  isBad: boolean;
  language: Language;
  pause: number;
  onPlaced: (placed: OrderAgainResponse) => void;
}): Ordering {
  const client = createClient(AgainService, useTransport());
  const queries = useQueryClient();
  const w = shopWords[language];
  const [ticked, setTicked] = useState<Partial<Record<ConsentKind, string>>>({});
  const [tried, setTried] = useState(false);
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState<string>();
  const [way, setWay] = useState<Way>();
  // Two clicks are one order, also if the first answer was lost.
  const key = useRef(newKey());
  const form = useRef<HTMLFormElement>(null);
  const { quote, error, asking, askAgain } = useQuote(
    what,
    async () => {
      const res = await client.quoteAgain({ customerId, ...asks });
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
    if (isBad || !quote.consents.every(agreed)) {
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
        ...asks,
        gross: quote.gross,
        facts: quote.facts,
        consents: quote.consents,
        ...more(),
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

  // It goes once nothing is missing any more.
  const missing = tried && !!quote && (isBad || !quote.consents.every(agreed));
  return {
    form,
    quote,
    error,
    asking,
    tried,
    busy,
    message: missing ? w.missing : message,
    way,
    agreed,
    tick: (c, on) => setTicked((all) => ({ ...all, [c.kind]: on ? c.text : undefined })),
    submit,
  };
}

/** The end of such a form: with what it is paid, what they agree to, and the button. */
export function OrderIt({ ordering: o, language }: { ordering: Ordering; language: Language }) {
  const w = shopWords[language];
  return (
    <>
      {o.error && <Notice tone="danger">{o.error}</Notice>}
      {!o.quote && !o.error && <p className="text-fg-muted">{w.loading}</p>}
      {o.quote && (
        <>
          <p>{o.way ? w.more.paidWith(wayName(o.way, language)) : w.more.payIt}</p>
          <Ticks
            quote={o.quote}
            agreed={o.agreed}
            onTick={o.tick}
            tried={o.tried}
            language={language}
          />
          <OrderButton quote={o.quote} asking={o.asking} busy={o.busy} language={language}>
            {o.message && <Notice tone="danger">{o.message}</Notice>}
          </OrderButton>
        </>
      )}
    </>
  );
}

/** What comes after the order. */
export function Placed({
  customerId,
  placed: p,
  language,
  another,
  onAnother,
}: {
  customerId: string;
  placed: OrderAgainResponse;
  language: Language;
  /** What the last button says. */
  another: string;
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
        <Button onClick={onAnother}>{another}</Button>
      </div>
    </section>
  );
}
