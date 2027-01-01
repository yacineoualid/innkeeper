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
import { at } from "../lib/frontWords.ts";
import { useWide } from "../lib/wide.ts";
import {
  type BuyerDraft,
  type BuyerField,
  buyerOf,
  emptyBuyer,
  hasRegion,
  missingIn,
  priceKey,
} from "./buyer.ts";
import { type Chosen, DomainChoice, isNoDomain, type Which } from "./DomainChoice.tsx";
import { BuyerHolder } from "./DomainParts.tsx";
import { domainWords } from "./domainWords.ts";
import {
  asked,
  buyerAsHolder,
  type HolderDraft,
  holderDraft,
  holderOf,
  missingInHolder,
} from "./holder.ts";
import { type Fields, type FieldsState, PayFields } from "./PayFields.tsx";
import {
  beginsWith,
  isBadDomain,
  Often,
  OrderButton,
  Part,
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
  domain = "",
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
  /** A name that they found before they came here. */
  domain?: string;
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
      found={front.domains && goods.site ? domain : ""}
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
  found,
  language,
  pause,
  leave,
}: {
  client: ShopClient;
  front: ReadShopfrontResponse;
  goods: Goods;
  first?: string;
  linked: string;
  found: string;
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
  const [which, setWhich] = useState<Which>(found ? "new" : "later");
  const [chosen, setChosen] = useState<Chosen | undefined>(found ? { name: found } : undefined);
  const [other, setOther] = useState<HolderDraft>();
  const [own, setOwn] = useState(() => holderDraft(undefined, front.country));
  const [ticked, setTicked] = useState<Partial<Record<ConsentKind, string>>>({});
  const [tried, setTried] = useState(false);
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState<string>();
  const [state, setState] = useState<FieldsState>("loading");
  const fields = useRef<Fields>(undefined);
  const form = useRef<HTMLFormElement>(null);
  // The order that this page placed last. The next one takes its place.
  const token = useRef("");
  const both = front.domains && goods.site;
  const registers = both && which === "new" ? chosen : undefined;
  const { quote, error, asking, askAgain } = useQuote(
    `${priceId} ${voucher} ${language} ${priceKey(draft, voucher)} ${registers?.name ?? ""}`,
    () =>
      client.quote({
        priceId,
        voucher,
        language,
        buyer: buyerOf(draft, language),
        wish: registers && { name: registers.name },
      }),
    pause,
  );
  // Whose the domain is to be: whoever orders, or somebody else.
  const holder = other ?? buyerAsHolder(draft, own);
  const asks = quote?.domainAsks ?? [];
  const noHolder = registers ? missingInHolder(holder, domainWords[language], w.required) : {};
  const badDomain = !both
    ? isBadDomain(domain)
    : which === "mine"
      ? isNoDomain(domain)
      : which === "new" && (!chosen || !!quote?.domainProblem);
  const missing = useMemo(() => missingIn(draft, w), [draft, w]);
  const countries = useMemo(() => countriesIn(language), [language]);
  const way: Way = quote && !quote.checkout ? "transfer" : quote?.transfer ? wanted : "online";
  const title = w.orderTitle(goods.name);
  // What belongs to the sum stands beside it, where there is room. On a phone, the sum is a line.
  const wide = useWide();
  const often = <Often goods={goods} value={priceId} onChange={setPriceId} language={language} />;

  useEffect(() => {
    document.title = `${title} – ${front.host}`;
  }, [title, front.host]);

  const set = (change: Partial<BuyerDraft>) => setDraft((d) => ({ ...d, ...change }));
  // Registries want some of it that a bill does without.
  const problem = (f: BuyerField) =>
    tried ? (missing[f] ?? (other || f === "taxNumber" || f === "name" ? "" : noHolder[f])) : "";
  // A tick is for the words that stood there. If they change, it is gone.
  const agreed = (c: Tick) => ticked[c.kind] === c.text;

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (busy || !quote) return;
    setTried(true);
    setMessage(undefined);
    if (
      Object.keys(missing).length > 0 ||
      Object.keys(noHolder).length > 0 ||
      asked(holder, asks).some((q) => !holder.answers[q]) ||
      badDomain ||
      !quote.consents.every(agreed)
    ) {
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
        what: {
          priceId,
          voucher,
          language,
          buyer: buyerOf(draft, language),
          wish: registers && { name: registers.name, holder: holderOf(holder, asks) },
        },
        gross: quote.gross,
        facts: quote.facts,
        consents: quote.consents,
        transfer: way === "transfer",
        keepText: way === "online" ? quote.keepText : "",
        token: token.current,
        begins: goods.site ? begins : SiteBegins.UNSPECIFIED,
        domain: goods.site && (which === "mine" || !both) ? domain.trim() : "",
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

  const reduction = (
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
  );
  const sum = (
    <Sum
      quote={quote}
      asking={asking}
      title={goods.name}
      before={wide && often}
      after={wide && reduction}
      className="lg:col-start-2 lg:row-start-1"
      language={language}
    />
  );
  return (
    <form
      ref={form}
      onSubmit={submit}
      noValidate
      aria-label={title}
      className="flex flex-col gap-6"
    >
      <div className="flex flex-col items-start gap-1">
        <a
          href={at("/store", language)}
          className="text-sm text-primary-fg underline underline-offset-4"
        >
          {w.back}
        </a>
        <h1 className="text-3xl leading-tight font-semibold tracking-tight break-words sm:text-4xl sm:tracking-tighter">
          {title}
        </h1>
      </div>
      <div className="grid items-start gap-5 lg:grid-cols-[minmax(0,1fr)_20rem]">
        {wide && sum}
        <div className="flex min-w-0 flex-col gap-5 lg:col-start-1 lg:row-start-1">
          {!wide && often}
          {goods.site && (
            <Part number={1} title={w.site}>
              <SiteWish
                goods={goods}
                begins={begins}
                onBegins={setBegins}
                domain={domain}
                onDomain={setDomain}
                bad={tried && isBadDomain(domain)}
                asksDomain={!both}
                language={language}
              />
              {both && (
                <DomainChoice
                  find={async (text, page) =>
                    (await client.findNames({ text, page, language })).found
                  }
                  which={which}
                  onWhich={setWhich}
                  chosen={chosen}
                  onChosen={setChosen}
                  problem={asking ? "" : quote?.domainProblem}
                  domain={domain}
                  onDomain={setDomain}
                  tried={tried}
                  language={language}
                />
              )}
            </Part>
          )}
          <Part number={goods.site ? 2 : 1} title={w.you}>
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
            {registers && (
              <BuyerHolder
                draft={holder}
                onChange={other ? setOther : setOwn}
                other={!!other}
                onOther={(on) => setOther(on ? holderDraft(undefined, draft.country) : undefined)}
                asks={asks}
                missing={noHolder}
                tried={tried}
                language={language}
              />
            )}
          </Part>
          {error && <Notice tone="danger">{error}</Notice>}
          {!quote && !error && <p className="text-fg-muted">{w.loading}</p>}
          {quote && (
            <>
              <Part number={goods.site ? 3 : 2} title={w.pay}>
                {quote.checkout && quote.transfer && (
                  <ChoiceGroup<Way>
                    legend={w.pay}
                    hideLegend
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
                {!wide && reduction}
              </Part>
              <Part number={goods.site ? 4 : 3} title={w.yourOrder}>
                <Ticks
                  quote={quote}
                  agreed={agreed}
                  onTick={(c, on) =>
                    setTicked((all) => ({ ...all, [c.kind]: on ? c.text : undefined }))
                  }
                  tried={tried}
                  language={language}
                />
                <OrderButton quote={quote} asking={asking} busy={busy} wide language={language}>
                  {message && <Notice tone="danger">{message}</Notice>}
                </OrderButton>
              </Part>
            </>
          )}
        </div>
        {!wide && sum}
      </div>
    </form>
  );
}

function NumberSays({ state, language }: { state: NumberState; language: Language }) {
  const w = shopWords[language];
  if (state === NumberState.BAD) return <Notice tone="warning">{w.numberBad}</Notice>;
  if (state === NumberState.ASKING) return <Notice tone="info">{w.numberAsking}</Notice>;
  return null;
}
