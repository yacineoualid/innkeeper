// SPDX-License-Identifier: AGPL-3.0-only

import {
  type ConsentKind,
  type Goods,
  type Money,
  NumberState,
  type QuoteResponse,
  type ReadShopfrontResponse,
  SiteBegins,
} from "@innkeeper/api";
import {
  Button,
  Checkbox,
  ChoiceGroup,
  Field,
  Notice,
  PrimaryButton,
  SelectField,
} from "@innkeeper/ui";
import { type FormEvent, type ReactNode, useEffect, useMemo, useRef, useState } from "react";
import { countriesIn } from "../lib/countries.ts";
import { errorMessage } from "../lib/errors.ts";
import { moneyText } from "../lib/money.ts";
import {
  type BuyerDraft,
  type BuyerField,
  buyerOf,
  emptyBuyer,
  hasRegion,
  missingIn,
  priceKey,
} from "./buyer.ts";
import { type Fields, type FieldsState, PayFields } from "./PayFields.tsx";
import { at, NotHere, type ShopClient } from "./ShopApp.tsx";
import { type Language, periodNames, perPeriod, shopWords } from "./words.ts";

/** How long somebody has to stop typing before the price is asked for. */
const PAUSE = 400;

/** One page for an order (ADR-0051, decisions 6 to 11). */
export function OrderPage({
  client,
  front,
  productId,
  period,
  voucher,
  language,
  pause = PAUSE,
  leave = (url) => location.assign(url),
}: {
  client: ShopClient;
  front: ReadShopfrontResponse;
  productId: string;
  /** What the link asks for, such as "year". */
  period: string;
  voucher: string;
  language: Language;
  pause?: number;
  leave?: (url: string) => void;
}) {
  const goods = front.goods.find((g) => g.productId === productId);
  if (!goods?.offers[0]) return <NotHere language={language} text={shopWords[language].gone} />;
  return (
    <Order
      client={client}
      front={front}
      goods={goods}
      first={goods.offers.find((o) => o.period === periodNames[period])?.priceId}
      linked={voucher}
      language={language}
      pause={pause}
      leave={leave}
    />
  );
}

/** Asks for the price whenever something changes that decides about it. */
function useQuote(
  client: ShopClient,
  priceId: string,
  voucher: string,
  draft: BuyerDraft,
  language: Language,
  pause: number,
) {
  const [quote, setQuote] = useState<QuoteResponse>();
  const [error, setError] = useState<string>();
  const [asking, setAsking] = useState(true);
  const [again, setAgain] = useState(0);
  const key = `${priceId} ${voucher} ${language} ${priceKey(draft, voucher)} ${again}`;
  const what = useRef({ priceId, voucher, language, draft });
  what.current = { priceId, voucher, language, draft };
  const first = useRef(true);
  // biome-ignore lint/correctness/useExhaustiveDependencies: the key is all that decides
  useEffect(() => {
    let over = false;
    setAsking(true);
    const wait = setTimeout(
      () => {
        first.current = false;
        const { draft: d, ...rest } = what.current;
        client.quote({ ...rest, buyer: buyerOf(d, rest.language) }).then(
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
  }, [client, key, pause]);
  return { quote, error, asking, askAgain: () => setAgain((n) => n + 1) };
}

type Way = "online" | "transfer";

function Order({
  client,
  front,
  goods,
  first,
  linked,
  language,
  pause,
  leave,
}: {
  client: ShopClient;
  front: ReadShopfrontResponse;
  goods: Goods;
  first?: string;
  linked: string;
  language: Language;
  pause: number;
  leave: (url: string) => void;
}) {
  const w = shopWords[language];
  const [priceId, setPriceId] = useState(first ?? goods.offers[0]?.priceId ?? "");
  const [draft, setDraft] = useState(() => emptyBuyer(front.country));
  const [code, setCode] = useState(linked);
  const [voucher, setVoucher] = useState(linked);
  const [wanted, setWanted] = useState<Way>("online");
  const [begins, setBegins] = useState(goods.wordPress ? SiteBegins.WORD_PRESS : SiteBegins.EMPTY);
  const [domain, setDomain] = useState("");
  const [ticked, setTicked] = useState<Partial<Record<ConsentKind, string>>>({});
  const [tried, setTried] = useState(false);
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState<string>();
  const [state, setState] = useState<FieldsState>("loading");
  const fields = useRef<Fields>(undefined);
  const form = useRef<HTMLFormElement>(null);
  // The order that this page placed last. The next one takes its place.
  const token = useRef("");
  const { quote, error, asking, askAgain } = useQuote(
    client,
    priceId,
    voucher,
    draft,
    language,
    pause,
  );
  const missing = useMemo(() => missingIn(draft, w), [draft, w]);
  const countries = useMemo(() => countriesIn(language), [language]);
  const way: Way = quote && !quote.checkout ? "transfer" : quote?.transfer ? wanted : "online";
  const title = w.orderTitle(goods.name);

  useEffect(() => {
    document.title = `${title} – ${front.host}`;
  }, [title, front.host]);

  const set = (change: Partial<BuyerDraft>) => setDraft((d) => ({ ...d, ...change }));
  const problem = (f: BuyerField) => (tried ? missing[f] : undefined);
  const badDomain = domain.trim() !== "" && !/^[^\s./]+(\.[^\s./]+)+$/.test(domain.trim());
  // A tick is for the words that stood there. If they change, it is gone.
  const agreed = (c: { kind: ConsentKind; text: string }) => ticked[c.kind] === c.text;

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (busy || !quote) return;
    setTried(true);
    setMessage(undefined);
    if (Object.keys(missing).length > 0 || badDomain || !quote.consents.every(agreed)) {
      setMessage(w.missing);
      // Once the fields are marked.
      requestAnimationFrame(() =>
        form.current?.querySelector<HTMLElement>("[aria-invalid=true]")?.focus(),
      );
      return;
    }
    if (asking) return setMessage(w.otherPrice);
    if (quote.plusTax) return setMessage(w.waitForTax);
    setBusy(true);
    try {
      const pay = way === "online" ? fields.current : undefined;
      if (way === "online" && !pay) return setMessage(w.noFields);
      // It says at the fields what is missing.
      if (pay && (await pay.elements.submit()).error) return;
      const placed = await client.placeOrder({
        what: { priceId, voucher, language, buyer: buyerOf(draft, language) },
        gross: quote.gross,
        facts: quote.facts,
        consents: quote.consents,
        transfer: way === "transfer",
        keepText: way === "online" ? quote.keepText : "",
        token: token.current,
        begins: goods.site ? begins : SiteBegins.UNSPECIFIED,
        domain: goods.site ? domain.trim() : "",
      });
      token.current = placed.token;
      const done = `/store/done/${placed.token}`;
      if (pay && placed.forBrowser) {
        const { error: refused } = await pay.stripe.confirmPayment({
          elements: pay.elements,
          clientSecret: placed.forBrowser,
          redirect: "if_required",
          confirmParams: { return_url: location.origin + at(done, language) },
        });
        if (refused) {
          setMessage(refused.message ?? w.notPaid);
          // So that the host knows why, if somebody asks them.
          await client.finishOrder({ token: placed.token }).catch(() => undefined);
          return;
        }
      }
      leave(at(done, language));
    } catch (e) {
      setMessage(errorMessage(e));
      askAgain();
    } finally {
      setBusy(false);
    }
  }

  return (
    <form
      ref={form}
      onSubmit={submit}
      noValidate
      aria-label={title}
      className="grid items-start gap-8 lg:grid-cols-[minmax(0,1fr)_20rem]"
    >
      <div className="flex min-w-0 flex-col gap-8">
        <h1 className="text-3xl font-semibold tracking-tight break-words">{title}</h1>
        {goods.offers.length > 1 && (
          <ChoiceGroup
            legend={w.period}
            name="period"
            value={priceId}
            onChange={setPriceId}
            choices={goods.offers.map((o) => ({
              value: o.priceId,
              label: o.each
                ? `${moneyText(o.each, language)} ${perPeriod(language, o.period)}`
                : "",
              hint: [
                o.fee && w.once(moneyText(o.fee, language)),
                o.byTheMonth && w.byMonth(moneyText(o.byTheMonth, language)),
              ]
                .filter(Boolean)
                .join(", "),
            }))}
          />
        )}
        {goods.site && (
          <Part title={goods.wordPress ? undefined : w.begins}>
            {goods.wordPress && (
              <ChoiceGroup
                legend={w.begins}
                name="begins"
                layout="grid"
                value={begins}
                onChange={setBegins}
                choices={[
                  { value: SiteBegins.WORD_PRESS, label: w.wordPress, hint: w.wordPressHint },
                  { value: SiteBegins.EMPTY, label: w.empty, hint: w.emptyHint },
                ]}
              />
            )}
            <Field
              label={w.domain}
              hint={w.domainHint}
              error={tried && badDomain ? w.badDomain : undefined}
              autoCapitalize="none"
              autoComplete="off"
              spellCheck={false}
              inputMode="url"
              maxLength={253}
              value={domain}
              onChange={(e) => setDomain(e.target.value)}
            />
          </Part>
        )}
        <Part title={w.you}>
          <Field
            label={w.email}
            hint={w.emailHint}
            error={problem("email")}
            type="email"
            autoComplete="email"
            required
            value={draft.email}
            onChange={(e) => set({ email: e.target.value })}
          />
          <Checkbox
            label={w.forFirm}
            checked={draft.firm}
            onChange={(e) => set({ firm: e.target.checked })}
          />
          <Field
            label={draft.firm ? w.firm : w.name}
            error={problem("name")}
            autoComplete={draft.firm ? "organization" : "name"}
            maxLength={100}
            required
            value={draft.name}
            onChange={(e) => set({ name: e.target.value })}
          />
          {draft.firm && (
            <Field
              label={w.taxNumber}
              hint={w.taxNumberHint}
              autoComplete="off"
              maxLength={50}
              value={draft.taxNumber}
              onChange={(e) => set({ taxNumber: e.target.value })}
            />
          )}
          {draft.firm && draft.taxNumber && !asking && quote && (
            <NumberSays state={quote.numberState} language={language} />
          )}
          <Field
            label={w.street}
            error={problem("street")}
            autoComplete="address-line1"
            maxLength={120}
            required
            value={draft.street}
            onChange={(e) => set({ street: e.target.value })}
          />
          <div className="grid items-start gap-4 sm:grid-cols-[8rem_1fr]">
            <Field
              label={w.postcode}
              error={problem("postcode")}
              autoComplete="postal-code"
              maxLength={20}
              required
              value={draft.postcode}
              onChange={(e) => set({ postcode: e.target.value })}
            />
            <Field
              label={w.city}
              error={problem("city")}
              autoComplete="address-level2"
              maxLength={100}
              required
              value={draft.city}
              onChange={(e) => set({ city: e.target.value })}
            />
          </div>
          {hasRegion(draft.country) && (
            <Field
              label={w.region}
              hint={draft.country === "US" ? w.regionHint : undefined}
              error={problem("region")}
              autoComplete="address-level1"
              maxLength={100}
              value={draft.region}
              onChange={(e) => set({ region: e.target.value })}
            />
          )}
          <SelectField
            label={w.country}
            autoComplete="country"
            value={draft.country}
            onChange={(e) => set({ country: e.target.value })}
          >
            {countries.map((c) => (
              <option key={c.code} value={c.code}>
                {c.name}
              </option>
            ))}
          </SelectField>
        </Part>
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
            <Part title={quote.checkout && quote.transfer ? undefined : w.pay}>
              {quote.checkout && quote.transfer && (
                <ChoiceGroup<Way>
                  legend={w.pay}
                  name="way"
                  layout="grid"
                  value={way}
                  onChange={setWanted}
                  choices={[
                    { value: "online", label: w.online, hint: w.onlineHint },
                    { value: "transfer", label: w.transfer, hint: w.transferHint },
                  ]}
                />
              )}
              {quote.trial && way === "online" && <Notice tone="warning">{w.trial}</Notice>}
              {quote.checkout && way === "online" && (
                <>
                  {state === "loading" && <p className="text-fg-muted">{w.loading}</p>}
                  {state === "failed" && <Notice tone="danger">{w.noFields}</Notice>}
                  <PayFields
                    checkout={quote.checkout}
                    keep={quote.keepText !== ""}
                    language={language}
                    fields={fields}
                    onState={setState}
                  />
                  {quote.keepText && <p className="text-sm">{quote.keepText}</p>}
                  <p className="text-sm text-fg-muted">
                    {w.service(front.host)}{" "}
                    <a
                      href="https://stripe.com/privacy"
                      target="_blank"
                      rel="noreferrer"
                      className="underline underline-offset-4"
                    >
                      {w.privacy}
                    </a>
                  </p>
                </>
              )}
            </Part>
            <div className="flex flex-col gap-4">
              {quote.consents.map((c) => (
                <Checkbox
                  key={c.kind}
                  label={c.text}
                  checked={agreed(c)}
                  error={tried && !agreed(c) ? w.tick : undefined}
                  onChange={(e) =>
                    setTicked((all) => ({
                      ...all,
                      [c.kind]: e.target.checked ? c.text : undefined,
                    }))
                  }
                />
              ))}
              {quote.texts.length > 0 && (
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
                </p>
              )}
            </div>
            {/* The law wants all of this right above the button, and nothing in between. */}
            <div className="flex flex-col gap-4" aria-busy={asking}>
              <ul
                aria-label={w.yourOrder}
                className="flex flex-col gap-1.5 rounded-xl border border-line-strong bg-surface p-5"
              >
                {quote.facts.map((f, i) => (
                  <li key={f} className={i === 0 ? "font-semibold break-words" : "break-words"}>
                    {f}
                  </li>
                ))}
              </ul>
              <PrimaryButton type="submit" busy={busy}>
                {quote.button}
              </PrimaryButton>
              {message && <Notice tone="danger">{message}</Notice>}
            </div>
          </>
        )}
      </div>
      <Sum quote={quote} asking={asking} language={language} />
    </form>
  );
}

/** A part of the form. One that begins with a choice has its title from that. */
function Part({ title, children }: { title?: string; children: ReactNode }) {
  return (
    <section className="flex flex-col gap-4">
      {title && <h2 className="text-lg font-semibold">{title}</h2>}
      {children}
    </section>
  );
}

function NumberSays({ state, language }: { state: NumberState; language: Language }) {
  const w = shopWords[language];
  if (state === NumberState.BAD) return <Notice tone="warning">{w.numberBad}</Notice>;
  if (state === NumberState.ASKING) return <Notice tone="info">{w.numberAsking}</Notice>;
  return null;
}

/** The voucher is behind a link, so that nobody goes looking for one. */
function VoucherPart({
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

/** The sum, which stands beside the order all the time. */
function Sum({
  quote: q,
  asking,
  language,
}: {
  quote?: QuoteResponse;
  asking: boolean;
  language: Language;
}) {
  const w = shopWords[language];
  const money = (m?: Money) => (m ? moneyText(m, language) : "");
  return (
    <aside
      aria-label={w.sum}
      aria-busy={asking}
      className="sticky bottom-0 -mx-4 border-t border-line bg-surface p-4 lg:top-6 lg:bottom-auto lg:mx-0 lg:rounded-xl lg:border lg:p-5"
    >
      {q ? (
        <dl className="grid grid-cols-[1fr_auto] gap-x-4 gap-y-2 text-sm">
          {q.lines.map((l) => (
            <div key={l.description} className="col-span-2 hidden grid-cols-subgrid lg:grid">
              <dt className="min-w-0 break-words">{l.description}</dt>
              <dd className="text-end">{money(l.price)}</dd>
            </div>
          ))}
          <div className="col-span-2 grid grid-cols-subgrid text-base font-semibold lg:border-t lg:border-line lg:pt-2">
            <dt>{w.toPay}</dt>
            <dd aria-live="polite" className="text-end">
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
    </aside>
  );
}
