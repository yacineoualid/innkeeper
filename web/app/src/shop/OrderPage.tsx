// SPDX-License-Identifier: AGPL-3.0-only

import {
  type ConsentKind,
  type Goods,
  NumberState,
  type ReadShopfrontResponse,
  SiteBegins,
} from "@innkeeper/api";
import { Checkbox, ChoiceGroup, Field, Notice, SelectField } from "@innkeeper/ui";
import { type FormEvent, useEffect, useMemo, useRef, useState } from "react";
import { countriesIn } from "../lib/countries.ts";
import { errorMessage } from "../lib/errors.ts";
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
import {
  at,
  beginsWith,
  isBadDomain,
  OrderButton,
  Part,
  Periods,
  SiteWish,
  Sum,
  type Tick,
  Ticks,
  useQuote,
  VoucherPart,
} from "./parts.tsx";
import { NotHere, type ShopClient } from "./ShopApp.tsx";
import { type Language, periodNames, shopWords } from "./words.ts";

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
  const [begins, setBegins] = useState(beginsWith(goods));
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
    `${priceId} ${voucher} ${language} ${priceKey(draft, voucher)}`,
    () => client.quote({ priceId, voucher, language, buyer: buyerOf(draft, language) }),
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
  // A tick is for the words that stood there. If they change, it is gone.
  const agreed = (c: Tick) => ticked[c.kind] === c.text;

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (busy || !quote) return;
    setTried(true);
    setMessage(undefined);
    if (Object.keys(missing).length > 0 || isBadDomain(domain) || !quote.consents.every(agreed)) {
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
        <Periods goods={goods} value={priceId} onChange={setPriceId} language={language} />
        <SiteWish
          goods={goods}
          begins={begins}
          onBegins={setBegins}
          domain={domain}
          onDomain={setDomain}
          bad={tried && isBadDomain(domain)}
          language={language}
        />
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

function NumberSays({ state, language }: { state: NumberState; language: Language }) {
  const w = shopWords[language];
  if (state === NumberState.BAD) return <Notice tone="warning">{w.numberBad}</Notice>;
  if (state === NumberState.ASKING) return <Notice tone="info">{w.numberAsking}</Notice>;
  return null;
}
