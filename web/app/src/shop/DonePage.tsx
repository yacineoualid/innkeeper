// SPDX-License-Identifier: AGPL-3.0-only

import { timestampDate } from "@bufbuild/protobuf/wkt";
import {
  DomainStep,
  OrderAccount,
  type OrderedDomain,
  type OrderedSite,
  OrderState,
  type PlacedOrder,
  SiteBegins,
  SiteStep,
} from "@innkeeper/api";
import { Button, buttonClasses, Notice } from "@innkeeper/ui";
import { Circle, CircleCheck, LoaderCircle } from "lucide-react";
import { useCallback, useEffect, useRef, useState } from "react";
import { PayCodePicture } from "../components/billing/PayCodePicture.tsx";
import { errorMessage } from "../lib/errors.ts";
import { sentence } from "../lib/format.ts";
import { moneyText } from "../lib/money.ts";
import { type DomainPart, domainWords } from "./domainWords.ts";
import { at } from "./parts.tsx";
import { isNotFound, NotHere, type ShopClient } from "./ShopApp.tsx";
import { type Language, type Step, shopWords } from "./words.ts";

/** How long to wait before asking again whether it was paid, and how often. */
const AGAIN = 1500;
const TIMES = 8;
/** After as many times, a minute, it asks less often: a stranger may not ask without end. */
const MINUTE = 40;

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
  leave = (url) => location.assign(url),
}: {
  client: ShopClient;
  token: string;
  language: Language;
  /** The payment service sent them back, after their bank or its own page. */
  back: boolean;
  again?: number;
  /** Goes to another page. */
  leave?: (url: string) => void;
}) {
  const w = shopWords[language];
  const [order, setOrder] = useState<PlacedOrder>();
  const [error, setError] = useState<unknown>();
  const [checking, setChecking] = useState(true);

  const ask = useCallback(async () => {
    try {
      let known: PlacedOrder | undefined;
      for (let i = 0; ; i++) {
        let missed = false;
        try {
          known = (await client.finishOrder({ token })).order;
          setOrder(known);
        } catch (e) {
          // It goes on being made while the line is gone, or too many ask at once.
          if (!isMade(known) || isNotFound(e)) throw e;
          missed = true;
        }
        // One that was just paid is known in a moment.
        const paying = known?.state === OrderState.OPEN && !known.refusal && i < (back ? TIMES : 2);
        if (!paying && !isMade(known)) return;
        if (!paying) setChecking(false);
        // One that takes long takes longer than somebody looks at this page.
        const late = known?.site?.late || known?.registers?.late;
        const slower = missed || late ? 10 : i < MINUTE ? 1 : 3;
        await new Promise((resolve) => setTimeout(resolve, slower * again));
        if (gone.current) return;
      }
    } catch (e) {
      setError(e);
    } finally {
      setChecking(false);
    }
  }, [client, token, back, again]);
  const gone = useRef(false);
  useEffect(() => {
    gone.current = false;
    return () => {
      gone.current = true;
    };
  }, []);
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
        <p role="status">
          {order.again && order.state === OrderState.ACCEPTED ? w.more.accepted : text(order.host)}
        </p>
        {order.state === OrderState.OPEN && order.refusal && (
          <p className="text-fg-muted">{order.refusal}</p>
        )}
      </div>
      <p>
        {[
          order.productName,
          // In the panel, the domain is all that was ordered.
          !order.again && order.registers?.name,
        ]
          .filter(Boolean)
          .join(", ")}
        {order.gross && `, ${moneyText(order.gross, language)}`}
      </p>
      {order.state === OrderState.ACCEPTED && order.site && (
        <Site
          site={order.site}
          signsIn={order.account === OrderAccount.THERE}
          language={language}
        />
      )}
      {order.state === OrderState.ACCEPTED && order.reselling && <p>{w.access.reseller}</p>}
      {order.state === OrderState.ACCEPTED && order.registers && (
        <Registers
          domain={order.registers}
          wordPress={order.site?.begins === SiteBegins.WORD_PRESS}
          language={language}
        />
      )}
      {order.state === OrderState.REVIEW && (
        <Cancel client={client} token={token} language={language} onDone={setOrder} />
      )}
      {[OrderState.REVIEW, OrderState.REFUSED].includes(order.state) && order.hostEmail && (
        <p className="text-sm text-fg-muted">{w.review.ask(order.hostEmail)}</p>
      )}
      <Account order={order} client={client} token={token} language={language} leave={leave} />
      {order.again && order.account === OrderAccount.UNSPECIFIED && (
        <p>
          <a href="/panel" className={buttonClasses({ variant: "secondary" })}>
            {w.access.enter}
          </a>
        </p>
      )}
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

/** Ends an order that somebody of the host's has not looked at yet (ADR-0052). */
function Cancel({
  client,
  token,
  language,
  onDone,
}: {
  client: ShopClient;
  token: string;
  language: Language;
  onDone: (order: PlacedOrder) => void;
}) {
  const w = shopWords[language].review;
  const [asked, setAsked] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>();

  async function cancel() {
    setBusy(true);
    setError(undefined);
    try {
      const { order } = await client.cancelOrder({ token });
      if (order) onDone(order);
    } catch (e) {
      setError(e);
      setBusy(false);
    }
  }

  return (
    <div className="flex flex-col items-start gap-3">
      {asked ? (
        <>
          <p>{w.sure}</p>
          <div className="flex flex-wrap gap-3">
            <Button variant="danger" busy={busy} onClick={() => void cancel()}>
              {w.yes}
            </Button>
            <Button disabled={busy} onClick={() => setAsked(false)}>
              {w.no}
            </Button>
          </div>
        </>
      ) : (
        <Button onClick={() => setAsked(true)}>{w.cancel}</Button>
      )}
      {error !== undefined && <Notice tone="danger">{errorMessage(error)}</Notice>}
    </div>
  );
}

/**
 * Leads to the account of whoever ordered, while their site is being made (ADR-0051,
 * decision 19). It is made on a page of its own: this one has Stripe's program beside it.
 */
function Account({
  order,
  client,
  token,
  language,
  leave,
}: {
  order: PlacedOrder;
  client: ShopClient;
  token: string;
  language: Language;
  leave: (url: string) => void;
}) {
  const w = shopWords[language].access;
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>();
  if (order.account === OrderAccount.UNSPECIFIED) return null;

  async function open() {
    setBusy(true);
    setError(undefined);
    try {
      leave((await client.openAccount({ token })).url);
    } catch (e) {
      setError(e);
      setBusy(false);
    }
  }

  return (
    <section
      aria-label={w.title}
      className="flex flex-col items-start gap-4 rounded-xl border border-line bg-surface p-6"
    >
      <h2 className="text-lg font-semibold">{w.title}</h2>
      {order.account === OrderAccount.THERE ? (
        <a href="/panel" className={buttonClasses({ variant: "secondary" })}>
          {w.enter}
        </a>
      ) : (
        <>
          {!order.reselling && <p>{w.text}</p>}
          <p className="text-sm text-fg-muted">{w.passkey}</p>
          <Button variant="primary" busy={busy} onClick={() => void open()}>
            {w.open}
          </Button>
          {error !== undefined && <Notice tone="danger">{errorMessage(error)}</Notice>}
          <p className="text-sm text-fg-muted">{w.later}</p>
        </>
      )}
    </section>
  );
}

/** Whether something is being made for an order, so that it is worth asking again. */
const isMade = (o?: PlacedOrder) =>
  o?.state === OrderState.ACCEPTED &&
  ((o.site !== undefined && o.site.step !== SiteStep.READY) ||
    (o.registers !== undefined && !isOver(o.registers.step)));

const isOver = (step: DomainStep) => [DomainStep.READY, DomainStep.LOST].includes(step);

/** What is made, one after another. The one at which it is now turns. */
function Steps({
  steps,
  language,
}: {
  steps: { name: string; label: string; step: "done" | "now" | "later" }[];
  language: Language;
}) {
  const w = shopWords[language];
  return (
    <ol className="flex flex-col gap-3">
      {steps.map(({ name, label, step }) => (
        <li key={name} className="flex items-center gap-3">
          {step === "done" ? (
            <CircleCheck aria-hidden size={20} className="shrink-0 text-success-fg" />
          ) : step === "now" ? (
            <LoaderCircle
              aria-hidden
              size={20}
              className="shrink-0 animate-spin text-fg-muted motion-reduce:animate-none"
            />
          ) : (
            <Circle aria-hidden size={20} className="shrink-0 text-fg-muted" />
          )}
          <span className={step === "later" ? "text-fg-muted" : ""}>{label}</span>
          <span className="sr-only">
            {step === "done" ? `(${w.stepDone})` : step === "now" ? `(${w.stepNow})` : ""}
          </span>
        </li>
      ))}
    </ol>
  );
}

const domainSteps: [DomainPart, DomainStep][] = [
  ["dns", DomainStep.DNS],
  ["registry", DomainStep.REGISTRY],
  ["site", DomainStep.SITE],
];

/** A domain that is registered for them, step by step (ADR-0053). */
function Registers({
  domain: d,
  wordPress,
  language,
}: {
  domain: OrderedDomain;
  /** One was made with it. */
  wordPress: boolean;
  language: Language;
}) {
  const w = domainWords[language];
  const m = w.move;
  const [title, text] = d.moves
    ? d.step === DomainStep.READY
      ? [m.ready(d.name), m.readyText]
      : d.step === DomainStep.LOST
        ? [m.lost(d.name), m.lostText]
        : [m.making, d.needsThem ? "" : m.takes]
    : d.step === DomainStep.READY
      ? [w.ready(d.name), wordPress && !d.leftOut ? `${w.moves} ${w.readyText}` : w.readyText]
      : d.step === DomainStep.LOST
        ? d.back
          ? [w.hadBack.lost(d.name), w.hadBack.lostText]
          : [w.lost(d.name), w.lostText]
        : d.back
          ? [w.hadBack.comes(d.name), d.late ? w.late : w.hadBack.comesText]
          : [w.making, d.late ? w.late : w.closeIt];
  return (
    <section
      aria-label={title}
      className="flex flex-col gap-4 rounded-xl border border-line bg-surface p-6"
    >
      <h2 className="text-lg font-semibold break-words">{title}</h2>
      {!isOver(d.step) && !d.back && (
        <Steps
          language={language}
          steps={domainSteps.map(([name, step]) => ({
            name,
            label: d.moves && name === "registry" ? m.registry : w.steps[name],
            step: step < d.step ? "done" : step === d.step ? "now" : "later",
          }))}
        />
      )}
      <p role="status" className="text-fg-muted empty:hidden">
        {text}
      </p>
      {d.waitsForHolder && <Notice tone="warning">{m.holder}</Notice>}
      {d.needsThem && (
        <Notice tone="warning" title={m.needsYou}>
          <div className="flex flex-col items-start gap-3">
            <p>{m.needsText}</p>
            <a
              href={`/panel/domains/${d.customerId}/${d.domainId}`}
              className={buttonClasses({ variant: "primary" })}
            >
              {m.toIt}
            </a>
          </div>
        </Notice>
      )}
      {d.leftOut && <Notice tone="warning">{sentence(w.leftOut(d.leftOut))}</Notice>}
      {d.proofOpen && d.step !== DomainStep.LOST && (
        <Notice tone="warning">{w.proof(d.name)}</Notice>
      )}
    </section>
  );
}

const madeSteps: [Step, SiteStep][] = [
  ["paid", SiteStep.MONEY],
  ["project", SiteStep.PROJECT],
  ["site", SiteStep.SITE],
  ["wordPress", SiteStep.APP],
  ["answer", SiteStep.ANSWER],
];

/** What is made for them, step by step, and then where it is. */
function Site({
  site: s,
  signsIn,
  language,
}: {
  site: OrderedSite;
  /** They have an account, so that the panel lets them in. */
  signsIn: boolean;
  language: Language;
}) {
  const w = shopWords[language];
  const wordPress = s.begins === SiteBegins.WORD_PRESS;
  if (s.step !== SiteStep.READY) {
    const steps = madeSteps.filter(([name]) => name !== "wordPress" || wordPress);
    const now = steps.find(([, step]) => step >= s.step)?.[0];
    return (
      <section
        aria-label={w.making}
        className="flex flex-col gap-4 rounded-xl border border-line bg-surface p-6"
      >
        <h2 className="text-lg font-semibold">{w.making}</h2>
        <Steps
          language={language}
          steps={steps.map(([name, step]) => ({
            name,
            label: w.steps[name],
            step: step < s.step ? "done" : name === now ? "now" : "later",
          }))}
        />
        <p role="status" className="text-fg-muted">
          {s.late ? w.late : w.closeIt}
        </p>
      </section>
    );
  }
  if (s.begins === SiteBegins.BRING) {
    return (
      <section
        aria-label={w.toBring.ready}
        className="flex flex-col gap-4 rounded-xl border border-line bg-surface p-6"
      >
        <div role="status" className="flex flex-col gap-1">
          <h2 className="text-lg font-semibold">{w.toBring.ready}</h2>
          <p>{w.toBring.text}</p>
        </div>
        {signsIn && (
          <p>
            <a
              href={`/panel/projects/${s.projectId}/bring`}
              className={buttonClasses({ variant: "primary" })}
            >
              {w.toBring.go}
            </a>
          </p>
        )}
        <p className="text-sm">{w.toBring.domain}</p>
      </section>
    );
  }
  return (
    <section
      aria-label={w.ready}
      className="flex flex-col gap-4 rounded-xl border border-line bg-surface p-6"
    >
      <div role="status" className="flex flex-col gap-1">
        <h2 className="text-lg font-semibold">{w.ready}</h2>
        <p className="break-all">{s.address.replace("https://", "")}</p>
      </div>
      <p>
        <a
          href={s.address}
          target="_blank"
          rel="noreferrer"
          className={buttonClasses({ variant: "primary" })}
        >
          {w.open}
        </a>
      </p>
      <p className="text-sm">{w.readyText(wordPress)}</p>
      {s.domainLeftOut && <Notice tone="warning">{w.domainNot(s.domain)}</Notice>}
      {s.records.length > 0 && (
        <div className="flex flex-col gap-2 text-sm">
          <p>{w.domainNext(s.domain)}</p>
          <ul className="flex flex-col gap-1 font-mono">
            {s.records.map((r) => (
              <li key={`${r.name} ${r.type}`} className="break-all">
                {r.name} {r.type} {r.value}
              </li>
            ))}
          </ul>
          <p>{w.domainThen(wordPress)}</p>
          {s.records[0]?.type === "TXT" && <p>{w.domainProof}</p>}
        </div>
      )}
    </section>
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
