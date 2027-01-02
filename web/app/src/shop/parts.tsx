// SPDX-License-Identifier: AGPL-3.0-only

// What the page for an order has in common with that in the panel, where customers order something
// more. Nothing here knows of a payment service.

import type { ConsentKind, Goods, Money, QuoteResponse } from "@innkeeper/api";
import { SiteBegins } from "@innkeeper/api";
import { Button, Checkbox, ChoiceGroup, cx, Field, SegmentedControl } from "@innkeeper/ui";
import { type ReactNode, useEffect, useRef, useState } from "react";
import { errorMessage } from "../lib/errors.ts";
import { at } from "../lib/frontWords.ts";
import { moneyText } from "../lib/money.ts";
import { type Language, perPeriod, shopWords } from "./words.ts";

/**
 * The page on which something is ordered, together with a domain. The name is behind a #, which no
 * browser sends, so that no log has it.
 */
export const orderOf = (productId: string, language: Language, domain: string) =>
  `${at(`/store/order/${productId}`, language)}#domain=${encodeURIComponent(domain)}`;

/** The domain for which such a page is, or nothing. */
export const domainOf = (hash: string) =>
  new URLSearchParams(hash.replace(/^#/, "")).get("domain") ?? "";

/** The page on which domains are found, with a name to begin with, behind a # as well. */
export const nameIn = (language: Language, name: string) =>
  `${at("/store/domains", language)}${name ? `#name=${encodeURIComponent(name)}` : ""}`;

export const nameOf = (hash: string) =>
  new URLSearchParams(hash.replace(/^#/, "")).get("name") ?? "";

/** What somebody ticks, with the words that stand there. */
export type Tick = { kind: ConsentKind; text: string };

/** Asks for the price whenever the key changes, which is all that decides about it. */
export function useQuote(key: string, ask: () => Promise<QuoteResponse>, pause: number) {
  const [quote, setQuote] = useState<QuoteResponse>();
  const [error, setError] = useState<string>();
  const [asking, setAsking] = useState(true);
  const [again, setAgain] = useState(0);
  const what = useRef(ask);
  what.current = ask;
  const first = useRef(true);
  // biome-ignore lint/correctness/useExhaustiveDependencies: the key is all that decides
  useEffect(() => {
    let over = false;
    setAsking(true);
    const wait = setTimeout(
      () => {
        first.current = false;
        what.current().then(
          (q) => {
            if (over) return;
            setQuote(q);
            setError(undefined);
            setAsking(false);
          },
          (e) => {
            if (over) return;
            setQuote(undefined);
            setError(errorMessage(e));
            setAsking(false);
          },
        );
      },
      first.current ? 0 : pause,
    );
    return () => {
      over = true;
      clearTimeout(wait);
    };
  }, [key, again, pause]);
  return { quote, error, asking, askAgain: () => setAgain((n) => n + 1) };
}

/** A part of the form. One that begins with a choice has its title from that. */
export function Part({
  number,
  title,
  children,
}: {
  /** In an order of several parts: which one it is. */
  number?: number;
  title?: string;
  children: ReactNode;
}) {
  if (number) {
    return (
      <section
        aria-label={title}
        className="flex flex-col gap-4.5 rounded-2xl border border-line bg-surface p-4.5 sm:p-6.5"
      >
        <h2 className="flex items-center gap-3 text-lg font-semibold tracking-tight sm:text-xl">
          <span
            aria-hidden
            className="grid size-7 shrink-0 place-items-center rounded-full bg-primary-soft text-sm text-primary-fg"
          >
            {number}
          </span>
          {title}
        </h2>
        {children}
      </section>
    );
  }
  return (
    <section className="flex flex-col gap-4">
      {title && <h2 className="text-lg font-semibold">{title}</h2>}
      {children}
    </section>
  );
}

/** How often it is paid, if there is a choice. */
export function Periods({
  goods,
  value,
  onChange,
  language,
}: {
  goods: Goods;
  value: string;
  onChange: (priceId: string) => void;
  language: Language;
}) {
  const w = shopWords[language];
  if (goods.offers.length < 2) return null;
  return (
    <ChoiceGroup
      legend={w.period}
      name="period"
      value={value}
      onChange={onChange}
      choices={goods.offers.map((o) => ({
        value: o.priceId,
        label: o.each ? `${moneyText(o.each, language)} ${perPeriod(language, o.period)}` : "",
        hint: [
          o.fee && w.once(moneyText(o.fee, language)),
          o.byTheMonth && w.byMonth(moneyText(o.byTheMonth, language)),
        ]
          .filter(Boolean)
          .join(", "),
      }))}
    />
  );
}

/** How often it is paid, beside the sum: that says what it costs. */
export function Often({
  goods,
  value,
  onChange,
  language,
}: {
  goods: Goods;
  value: string;
  onChange: (priceId: string) => void;
  language: Language;
}) {
  const w = shopWords[language];
  if (goods.offers.length < 2) return null;
  const offer = goods.offers.find((o) => o.priceId === value);
  return (
    <div className="flex flex-col gap-2">
      <SegmentedControl
        legend={w.period}
        hideLegend
        name="often"
        value={value}
        onChange={onChange}
        options={goods.offers.map((o) => ({
          value: o.priceId,
          label: w.oftens[o.period] ?? perPeriod(language, o.period),
        }))}
      />
      {offer?.byTheMonth && (
        <p className="text-sm text-fg-muted">
          {sentenceOf(w.byMonth(moneyText(offer.byTheMonth, language)))}
        </p>
      )}
    </div>
  );
}

/** How a site begins if nobody says anything. */
export const beginsWith = (goods: Goods): SiteBegins =>
  goods.wordPress ? SiteBegins.WORD_PRESS : SiteBegins.EMPTY;

export const isBadDomain = (domain: string): boolean =>
  domain.trim() !== "" && !/^[^\s./]+(\.[^\s./]+)+$/.test(domain.trim());

/** How the site is to begin, and the domain that they have. */
export function SiteWish({
  goods,
  begins,
  onBegins,
  domain,
  onDomain,
  bad,
  asksDomain = true,
  language,
}: {
  goods: Goods;
  begins: SiteBegins;
  onBegins: (begins: SiteBegins) => void;
  domain: string;
  onDomain: (domain: string) => void;
  bad: boolean;
  /** The domain that they have is asked for here, and not in a part of its own. */
  asksDomain?: boolean;
  language: Language;
}) {
  const w = shopWords[language];
  const choice = goods.wordPress || goods.bring;
  if (!goods.site || (!asksDomain && !choice)) return null;
  return (
    <Part title={choice ? undefined : w.begins}>
      {choice && (
        <ChoiceGroup
          legend={w.begins}
          name="begins"
          layout="grid"
          value={begins}
          onChange={onBegins}
          choices={[
            ...(goods.wordPress
              ? [{ value: SiteBegins.WORD_PRESS, label: w.wordPress, hint: w.wordPressHint }]
              : []),
            ...(goods.bring
              ? [{ value: SiteBegins.BRING, label: w.bring, hint: w.bringHint }]
              : []),
            { value: SiteBegins.EMPTY, label: w.empty, hint: w.emptyHint },
          ]}
        />
      )}
      {asksDomain && <OwnDomain value={domain} onChange={onDomain} bad={bad} language={language} />}
    </Part>
  );
}

/** The domain that they have already, somewhere else. */
export function OwnDomain({
  value,
  onChange,
  bad,
  label,
  wrong,
  language,
}: {
  value: string;
  onChange: (domain: string) => void;
  bad: boolean;
  /** Other words, where it cannot be left empty. */
  label?: string;
  wrong?: string;
  language: Language;
}) {
  const w = shopWords[language];
  return (
    <Field
      label={label ?? w.domain}
      hint={label ? undefined : w.domainHint}
      error={bad ? (wrong ?? w.badDomain) : undefined}
      autoCapitalize="none"
      autoComplete="off"
      spellCheck={false}
      inputMode="url"
      maxLength={253}
      value={value}
      onChange={(e) => onChange(e.target.value)}
    />
  );
}

/** The voucher is behind a link, so that nobody goes looking for one. */
export function VoucherPart({
  code,
  onCode,
  onUse,
  onAway,
  used,
  quote,
  language,
}: {
  code: string;
  onCode: (code: string) => void;
  onUse: () => void;
  onAway: () => void;
  used: string;
  quote?: QuoteResponse;
  language: Language;
}) {
  const w = shopWords[language];
  const [open, setOpen] = useState(code !== "");
  if (!open) {
    return (
      <div>
        <button
          type="button"
          onClick={() => setOpen(true)}
          className="text-sm underline underline-offset-4"
        >
          {w.voucherAsk}
        </button>
      </div>
    );
  }
  if (used && quote?.voucher) {
    return (
      <p className="flex flex-wrap items-center gap-3">
        <span>{w.voucherHolds(quote.voucher)}</span>
        <Button onClick={onAway}>{w.voucherAway}</Button>
      </p>
    );
  }
  return (
    <div className="flex flex-wrap items-end gap-3">
      <Field
        label={w.voucher}
        autoComplete="off"
        maxLength={64}
        value={code}
        error={used ? sentenceOf(quote?.voucherProblem) : undefined}
        onChange={(e) => onCode(e.target.value)}
        onKeyDown={(e) => {
          if (e.key !== "Enter") return;
          e.preventDefault(); // it uses the voucher, and does not order
          onUse();
        }}
      />
      <Button onClick={onUse} disabled={!code.trim()}>
        {w.voucherUse}
      </Button>
    </div>
  );
}

const sentenceOf = (text?: string) =>
  text ? `${text.charAt(0).toUpperCase()}${text.slice(1)}.` : undefined;

/** The addresses in what somebody ticks. A click on the words themselves ticks them. */
export const addressesIn = (text: string) =>
  (text.match(/https:\/\/[^\s]+/g) ?? []).map((url) => url.replace(/[.,:;)]+$/, ""));

/** What has to be ticked, and the texts that it is about. */
export function Ticks({
  quote,
  agreed,
  onTick,
  tried,
  language,
}: {
  quote: QuoteResponse;
  agreed: (c: Tick) => boolean;
  onTick: (c: Tick, on: boolean) => void;
  tried: boolean;
  language: Language;
}) {
  const w = shopWords[language];
  const outside = quote.consents.flatMap((c) => addressesIn(c.text));
  return (
    <div className="flex flex-col gap-4">
      {quote.consents.map((c) => (
        <Checkbox
          key={c.kind}
          label={c.text}
          checked={agreed(c)}
          error={tried && !agreed(c) ? w.tick : undefined}
          onChange={(e) => onTick(c, e.target.checked)}
        />
      ))}
      {quote.texts.length + outside.length > 0 && (
        <p className="flex flex-wrap gap-x-4 gap-y-1 text-sm">
          <span>{w.readTexts}</span>
          {quote.texts.map((t) => (
            <a
              key={t.versionId}
              href={at(`/store/text/${t.versionId}`, language)}
              target="_blank"
              rel="noreferrer"
              className="underline underline-offset-4"
            >
              {t.name}
            </a>
          ))}
          {outside.map((url) => (
            <a
              key={url}
              href={url}
              target="_blank"
              rel="noreferrer"
              className="underline underline-offset-4"
            >
              {new URL(url).hostname.replace(/^www\./, "")}
            </a>
          ))}
        </p>
      )}
    </div>
  );
}

/** The law wants all of this right above the button, and nothing in between. */
export function OrderButton({
  quote,
  asking,
  busy,
  wide = false,
  language,
  children,
}: {
  quote: QuoteResponse;
  asking: boolean;
  busy: boolean;
  /** The button is as wide as the form, whose end it is. */
  wide?: boolean;
  language: Language;
  children?: ReactNode;
}) {
  return (
    <div className="flex flex-col gap-4" aria-busy={asking}>
      <ul
        aria-label={shopWords[language].yourOrder}
        className="flex flex-col gap-1.5 rounded-xl border border-line-strong bg-surface p-5"
      >
        {quote.facts.map((f, i) => {
          // Each thing that is ordered begins with its name.
          const second = i > 0 && f === quote.domainName;
          return (
            <li
              // biome-ignore lint/suspicious/noArrayIndexKey: two things can have the same words
              key={i}
              className={`break-words ${i === 0 || second ? "font-semibold" : ""} ${second ? "mt-2" : ""}`}
            >
              {f}
            </li>
          );
        })}
      </ul>
      <Button
        type="submit"
        variant="primary"
        busy={busy}
        size={wide ? "lg" : "md"}
        className={wide ? "min-h-14 w-full" : undefined}
      >
        {quote.button}
      </Button>
      {children}
    </div>
  );
}

/** The sum, which stands beside the order all the time. On a phone it is a line at the bottom. */
export function Sum({
  quote: q,
  asking,
  title,
  before,
  after,
  className,
  language,
}: {
  quote?: QuoteResponse;
  asking: boolean;
  /** What is ordered. */
  title?: string;
  /** What belongs to it, above and below the sum: for where there is room. */
  before?: ReactNode;
  after?: ReactNode;
  className?: string;
  language: Language;
}) {
  const w = shopWords[language];
  const money = (m?: Money) => (m ? moneyText(m, language) : "");
  return (
    <aside
      aria-label={w.sum}
      aria-busy={asking}
      className={cx(
        "sticky bottom-0 -mx-4 flex flex-col gap-4 border-t border-line bg-surface p-4 sm:-mx-6 sm:px-6 lg:top-6 lg:bottom-auto lg:mx-0 lg:rounded-2xl lg:border lg:p-6",
        className,
      )}
    >
      {title && (
        <h2 className="hidden text-lg font-semibold tracking-tight break-words lg:block">
          {title}
        </h2>
      )}
      {before}
      {q ? (
        <dl className="grid grid-cols-[1fr_auto] gap-x-4 gap-y-1.5 text-sm lg:gap-y-2.5">
          {q.lines.map((l) => (
            <div key={l.description} className="col-span-2 hidden grid-cols-subgrid lg:grid">
              <dt className="min-w-0 break-words">{l.description}</dt>
              <dd className="text-end">{money(l.price)}</dd>
            </div>
          ))}
          <div className="col-span-2 grid grid-cols-subgrid items-baseline text-base font-semibold lg:mt-1 lg:border-t lg:border-line lg:pt-3.5">
            <dt>{w.toPay}</dt>
            <dd aria-live="polite" className="text-end text-2xl tracking-tight">
              {money(q.gross)}
            </dd>
          </div>
          {(q.plusTax || (q.tax?.units ?? 0n) > 0n) && (
            <div className="col-span-2 grid grid-cols-subgrid text-fg-muted">
              <dt>{q.plusTax ? w.plusTax : w.tax}</dt>
              <dd className="text-end">{q.plusTax ? "" : money(q.tax)}</dd>
            </div>
          )}
        </dl>
      ) : (
        <p className="text-sm text-fg-muted">{w.loading}</p>
      )}
      {after}
    </aside>
  );
}
