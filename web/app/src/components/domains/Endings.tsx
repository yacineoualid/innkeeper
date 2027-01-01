// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  type AddTldsResponse,
  type Currency,
  type ListTldsResponse,
  type Registrar,
  SellerService,
  type Tld,
  TldService,
} from "@innkeeper/api";
import { Badge, Button, Card, EmptyState, Field, Notice, SelectField, Switch } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { ArrowDown, ArrowUp, Globe } from "lucide-react";
import { type FormEvent, useState } from "react";
import {
  changedPrices,
  type EndingDraft,
  endingDrafts,
  endingNames,
  roundings,
  ruleDraft,
  taxIn,
  withProposals,
} from "../../lib/endings.ts";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";
import { moneyText, parseAmount } from "../../lib/money.ts";
import { registrarInfo } from "../../lib/registrars.ts";
import { EarlierPrices } from "../sales/EarlierPrices.tsx";

/** The endings that are sold, such as .com, with their prices (ADR-0053, decisions 5 to 9). */
export function Endings({
  registrars,
  canManage,
}: {
  registrars: Registrar[];
  canManage: boolean;
}) {
  const { data, error, isPending, refetch } = useQuery(TldService.method.listTlds, {});
  const currencies = useQuery(SellerService.method.listCurrencies, {}).data?.currencies;
  const [chosen, setChosen] = useState("");
  const currency = currencies?.find((c) => c.code === (chosen || data?.currency));
  return (
    <Card
      title="Endings"
      description="What comes after the name, such as .com. Each has one price for a year, the first one and all others."
    >
      <div className="flex flex-col gap-6 text-sm">
        {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
        {isPending && <p className="text-fg-muted">Loading…</p>}
        {data?.tlds.length === 0 && (
          <EmptyState icon={<Globe size={28} />} title="No endings yet">
            Add those that your customers will want. Innkeeper asks your registrar what each costs
            you.
          </EmptyState>
        )}
        {data && data.tlds.length > 0 && !data.nameServers && (
          <Notice tone="warning" title="This installation has no name servers">
            So your customers can only order domains that lead to another place.{" "}
            <Link
              to="/console/settings"
              hash="installation"
              className="underline underline-offset-4"
            >
              Enter their names in the settings
            </Link>
          </Notice>
        )}
        {data && data.tlds.length > 0 && currency && (
          <Prices
            // Other prices, or another currency, are another form.
            key={`${currency.code} ${data.tlds.map((e) => e.prices.map((p) => p.id)).join()}`}
            data={data}
            registrars={registrars}
            currency={currency}
            currencies={currencies ?? []}
            onCurrency={setChosen}
            canManage={canManage}
            onChange={refetch}
          />
        )}
        {canManage && data && <AddForm registrars={registrars} onChange={refetch} />}
      </div>
    </Card>
  );
}

function AddForm({
  registrars,
  onChange,
}: {
  registrars: Registrar[];
  onChange: () => Promise<unknown>;
}) {
  const client = createClient(TldService, useTransport());
  const [entered, setEntered] = useState("");
  const [registrarId, setRegistrarId] = useState("");
  const [said, setSaid] = useState<AddTldsResponse>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  async function add(event: FormEvent) {
    event.preventDefault();
    const names = endingNames(entered);
    if (names.length === 0) return setError("Enter an ending, such as .com.");
    setBusy(true);
    setError(undefined);
    setSaid(undefined);
    try {
      setSaid(await client.addTlds({ names, registrarId }));
      setEntered("");
      await onChange();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <form onSubmit={add} noValidate aria-label="Add endings" className="flex flex-col gap-3">
      <div className="grid items-start gap-3 sm:grid-cols-[minmax(0,2fr)_minmax(0,1fr)_max-content]">
        <Field
          label="Add endings"
          hint="With spaces between them, such as .com .de .eu"
          autoComplete="off"
          autoCapitalize="none"
          spellCheck={false}
          value={entered}
          onChange={(e) => setEntered(e.target.value)}
        />
        {registrars.length > 1 ? (
          <SelectField
            label="Registered with"
            value={registrarId}
            onChange={(e) => setRegistrarId(e.target.value)}
          >
            <option value="">Whoever takes less</option>
            {registrars.map((r) => (
              <option key={r.id} value={r.id}>
                {registrarInfo(r.kind).name}
              </option>
            ))}
          </SelectField>
        ) : (
          <span aria-hidden className="hidden sm:block" />
        )}
        <div className="sm:mt-7">
          <Button type="submit" busy={busy}>
            Add
          </Button>
        </div>
      </div>
      {error && <Notice tone="danger">{error}</Notice>}
      {said && (
        <div role="status" className="flex flex-col gap-2">
          {said.added.length > 0 && (
            <p>Added: {said.added.map((n) => `.${n}`).join(", ")}. Now they need a price.</p>
          )}
          {said.refused.length > 0 && (
            <Notice tone="warning" title="Not added">
              <ul className="flex flex-col gap-1">
                {said.refused.map((r) => (
                  <li key={r.name}>
                    <span className="font-medium">.{r.name}</span>: {r.why}
                  </li>
                ))}
              </ul>
            </Notice>
          )}
        </div>
      )}
    </form>
  );
}

function Prices({
  data,
  registrars,
  currency,
  currencies,
  onCurrency,
  canManage,
  onChange,
}: {
  data: ListTldsResponse;
  registrars: Registrar[];
  currency: Currency;
  currencies: Currency[];
  onCurrency: (code: string) => void;
  canManage: boolean;
  onChange: () => Promise<unknown>;
}) {
  const client = createClient(TldService, useTransport());
  const endings = data.tlds;
  const [drafts, setDrafts] = useState(() => endingDrafts(endings, currency.code));
  const [taxIncluded, setTaxIncluded] = useState(
    () => taxIn(endings, currency.code) ?? data.rule?.taxIncluded ?? true,
  );
  const [busy, setBusy] = useState("");
  const [error, setError] = useState<string>();
  const [told, setTold] = useState("");
  const changed = changedPrices(endings, drafts, currency, taxIncluded);
  const count = "prices" in changed ? changed.prices.length : 1;

  async function run(what: string, action: () => Promise<unknown>) {
    setBusy(what);
    setError(undefined);
    setTold("");
    try {
      await action();
      await onChange();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy("");
    }
  }
  function save(event: FormEvent) {
    event.preventDefault();
    if ("error" in changed) return setError(changed.error);
    const prices = changed.prices;
    void run("save", () => client.setTldPrices({ currency: currency.code, taxIncluded, prices }));
  }
  const move = (from: number, to: number) => {
    const ids = endings.map((e) => e.id);
    const [id] = ids.splice(from, 1);
    if (id) ids.splice(to, 0, id);
    void run("sort", () => client.sortTlds({ ids }));
  };
  const unsold = endings.filter((e) => !e.onSale && !e.cannot && e.prices.length > 0);
  return (
    <div className="flex flex-col gap-4">
      {canManage && (
        <Proposal
          data={data}
          currency={currency}
          taxIncluded={taxIncluded}
          onProposed={(drafted, n) => {
            setDrafts(drafted(drafts));
            setError(undefined);
            setTold(
              `${n === 1 ? "1 price is" : `${n} prices are`} proposed below. Nothing changes until you save them.`,
            );
          }}
        />
      )}
      <form
        onSubmit={save}
        noValidate
        aria-label="Prices of endings"
        className="flex flex-col gap-4"
      >
        {canManage && (
          <div className="grid gap-3 sm:max-w-xl sm:grid-cols-2">
            <SelectField
              label="Prices in"
              value={currency.code}
              onChange={(e) => onCurrency(e.target.value)}
            >
              {currencies.map((c) => (
                <option key={c.code} value={c.code}>
                  {c.code} – {c.name}
                </option>
              ))}
            </SelectField>
            <SelectField
              label="Tax"
              value={taxIncluded ? "in" : "on"}
              onChange={(e) => setTaxIncluded(e.target.value === "in")}
            >
              <option value="in">Is in the prices</option>
              <option value="on">Comes on top</option>
            </SelectField>
          </div>
        )}
        <ul
          aria-label="Endings"
          className="flex flex-col divide-y divide-line border-y border-line"
        >
          {endings.map((e, i) => (
            <Item
              key={e.id}
              ending={e}
              registrars={registrars}
              currency={currency.code}
              draft={drafts[e.id] ?? { year: "", back: "" }}
              onDraft={(d) => setDrafts({ ...drafts, [e.id]: d })}
              canManage={canManage}
              busy={busy !== ""}
              onRun={run}
              onUp={i > 0 ? () => move(i, i - 1) : undefined}
              onDown={i < endings.length - 1 ? () => move(i, i + 1) : undefined}
            />
          ))}
        </ul>
        {error && <Notice tone="danger">{error}</Notice>}
        <p role="status" className="empty:hidden">
          {told}
        </p>
        {canManage && (
          <div className="flex flex-wrap gap-2">
            <Button type="submit" variant="primary" busy={busy === "save"} disabled={count === 0}>
              Save the prices
            </Button>
            {unsold.length > 0 && count === 0 && (
              <Button
                busy={busy === "sell"}
                onClick={() =>
                  void run("sell", () =>
                    client.sellTlds({ ids: unsold.map((e) => e.id), onSale: true }),
                  )
                }
              >
                {unsold.length === 1 ? "Put 1 on sale" : `Put ${unsold.length} on sale`}
              </Button>
            )}
            <Button
              busy={busy === "look"}
              onClick={() => void run("look", () => client.lookAtTlds({}))}
            >
              Ask what they cost now
            </Button>
          </div>
        )}
      </form>
    </div>
  );
}

/** A price for each ending from what the registrar charges, by a rule. */
function Proposal({
  data,
  currency,
  taxIncluded,
  onProposed,
}: {
  data: ListTldsResponse;
  currency: Currency;
  taxIncluded: boolean;
  onProposed: (
    drafted: (now: Record<string, EndingDraft>) => Record<string, EndingDraft>,
    count: number,
  ) => void;
}) {
  const client = createClient(TldService, useTransport());
  const [rule, setRule] = useState(() => ruleDraft(data.rule, currency.code));
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  async function propose(event: FormEvent) {
    event.preventDefault();
    const percent = Number(rule.percent.trim() || "0");
    const plus = parseAmount(rule.plus.trim() || "0", currency.decimals);
    if (!Number.isInteger(percent) || percent < 0 || percent > 1000) {
      return setError("Enter a whole number of percent, up to 1,000.");
    }
    if (plus === undefined) return setError("Enter the fixed sum as an amount, or nothing.");
    setBusy(true);
    setError(undefined);
    try {
      const { proposals } = await client.proposePrices({
        currency: currency.code,
        rule: {
          percent,
          plus: { units: plus, currency: currency.code },
          rounding: rule.rounding,
          taxIncluded,
        },
      });
      onProposed((now) => withProposals(now, proposals), proposals.length);
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <form
      onSubmit={propose}
      noValidate
      aria-label="Propose prices"
      className="flex flex-col gap-3 rounded-md border border-line p-3"
    >
      <p>Have prices proposed from what your registrar takes:</p>
      <div className="grid items-end gap-3 sm:grid-cols-[minmax(0,1fr)_minmax(0,1fr)_minmax(0,1.4fr)_max-content]">
        <Field
          label="On top, in percent"
          inputMode="numeric"
          autoComplete="off"
          value={rule.percent}
          onChange={(e) => setRule({ ...rule, percent: e.target.value })}
        />
        <Field
          label={`And in ${currency.code}`}
          inputMode="decimal"
          autoComplete="off"
          value={rule.plus}
          onChange={(e) => setRule({ ...rule, plus: e.target.value })}
        />
        <SelectField
          label="Rounded"
          value={rule.rounding}
          onChange={(e) => setRule({ ...rule, rounding: Number(e.target.value) })}
        >
          {roundings.map((r) => (
            <option key={r.value} value={r.value}>
              {r.label}
            </option>
          ))}
        </SelectField>
        <Button type="submit" busy={busy}>
          Propose prices
        </Button>
      </div>
      {error && <Notice tone="danger">{error}</Notice>}
    </form>
  );
}

function Item({
  ending: e,
  registrars,
  currency,
  draft,
  onDraft,
  canManage,
  busy,
  onRun,
  onUp,
  onDown,
}: {
  ending: Tld;
  registrars: Registrar[];
  currency: string;
  draft: EndingDraft;
  onDraft: (d: EndingDraft) => void;
  canManage: boolean;
  busy: boolean;
  onRun: (what: string, action: () => Promise<unknown>) => Promise<void>;
  onUp?: () => void;
  onDown?: () => void;
}) {
  const client = createClient(TldService, useTransport());
  const [more, setMore] = useState(false);
  const [earlier, setEarlier] = useState(false);
  const registrar = registrars.find((r) => r.id === e.registrarId);
  const others = registrars.filter((r) => r.id !== e.registrarId);
  const { costs } = e;
  const year = [costs?.register, costs?.renew, costs?.move].reduce(
    (most, a) => (a && a.units > (most?.units ?? -1n) ? a : most),
    undefined,
  );
  const elsewhere = year && costs?.yearHere && year.currency !== costs.yearHere.currency;
  const days = e.earlyDays + e.restoreDays;
  return (
    <li className="flex flex-col gap-3 py-4">
      <div className="grid items-start gap-x-4 gap-y-3 sm:grid-cols-[minmax(0,1.6fr)_minmax(0,1fr)_minmax(0,1fr)_max-content]">
        <div className="flex min-w-0 flex-col gap-1">
          <span className="flex flex-wrap items-center gap-2">
            <span className="text-base font-medium">.{e.name}</span>{" "}
            {!canManage && e.onSale && <Badge tone="success">On sale</Badge>}{" "}
            {e.domains > 0 && (
              <span className="text-fg-muted">
                {e.domains === 1 ? "1 domain" : `${e.domains} domains`}
              </span>
            )}
          </span>{" "}
          {year && (
            <span className="text-fg-muted">
              {registrar ? registrarInfo(registrar.kind).name : "The registrar"} takes{" "}
              {moneyText(year)}
              {elsewhere && costs?.yearHere && ` (${moneyText(costs.yearHere)})`} for a year
            </span>
          )}{" "}
          {e.left &&
            (e.left.units < 0n ? (
              <span className="font-medium text-danger">
                You lose {moneyText({ ...e.left, units: -e.left.units })} with each
              </span>
            ) : (
              <span>{moneyText(e.left)} is left for you, without the tax</span>
            ))}
        </div>
        {canManage ? (
          <>
            <Field
              label={`Price of .${e.name} for a year`}
              inputMode="decimal"
              autoComplete="off"
              value={draft.year}
              onChange={(x) => onDraft({ ...draft, year: x.target.value })}
            />
            <Field
              label={`To get a .${e.name} back`}
              hint={days > 0 ? `For ${days} days after it ran out` : "Empty: nobody can"}
              inputMode="decimal"
              autoComplete="off"
              value={draft.back}
              onChange={(x) => onDraft({ ...draft, back: x.target.value })}
            />
            <div className="flex flex-col items-end gap-2 sm:mt-7">
              <Switch
                label="On sale"
                checked={e.onSale}
                disabled={busy}
                onChange={(onSale) =>
                  void onRun("sell", () => client.sellTlds({ ids: [e.id], onSale }))
                }
              />
            </div>
          </>
        ) : (
          <>
            <span>{draft.year ? `${draft.year} ${currency} a year` : "No price"}</span>
            <span>{draft.back && `${draft.back} ${currency} to get one back`}</span>
          </>
        )}
      </div>
      {e.cannot && (
        <Notice tone="warning" title={e.onSale ? "Nobody can order it now" : "Cannot be sold now"}>
          {e.cannot}
        </Notice>
      )}
      {canManage && (
        <div className="flex flex-wrap items-center gap-2">
          <Button
            size="sm"
            aria-label={`Move .${e.name} up`}
            disabled={!onUp || busy}
            onClick={onUp}
          >
            <ArrowUp aria-hidden size={14} />
          </Button>
          <Button
            size="sm"
            aria-label={`Move .${e.name} down`}
            disabled={!onDown || busy}
            onClick={onDown}
          >
            <ArrowDown aria-hidden size={14} />
          </Button>
          <Button
            size="sm"
            aria-label={`More about .${e.name}`}
            aria-expanded={more}
            onClick={() => setMore(!more)}
          >
            More
          </Button>
        </div>
      )}
      {more && (
        <div className="flex flex-col gap-3 rounded-md border border-line p-3">
          <dl className="grid gap-x-6 gap-y-1 sm:grid-cols-[max-content_1fr]">
            <Cost name="The first year" amount={costs?.register} />
            <Cost name="Each other year" amount={costs?.renew} />
            <Cost name="Moving one here" amount={costs?.move} />
            <Cost name="Getting one back" amount={costs?.restore} />
            {e.earlyDays > 0 && (
              <Cost
                name={`In the first ${e.earlyDays} days`}
                amount={costs?.restoreEarly ?? costs?.renew}
              />
            )}
            <dt className="text-fg-muted">DNSSEC</dt>
            <dd>
              {e.signs
                ? "The registry takes Innkeeper’s keys"
                : "Innkeeper tries it, and cannot promise that it works"}
            </dd>
            {costs?.lookedAt && (
              <>
                <dt className="text-fg-muted">Asked</dt>
                <dd>{formatTime(costs.lookedAt)}</dd>
              </>
            )}
          </dl>
          <div className="flex flex-wrap gap-2">
            {others.map((r) => (
              <Button
                key={r.id}
                size="sm"
                disabled={busy}
                onClick={() =>
                  void onRun("registrar", () =>
                    client.setTldRegistrar({ id: e.id, registrarId: r.id }),
                  )
                }
              >
                Register new ones with {registrarInfo(r.kind).name}
              </Button>
            ))}
            {!earlier && (
              <Button size="sm" onClick={() => setEarlier(true)}>
                Earlier prices
              </Button>
            )}
            {e.domains === 0 && (
              <Button
                size="sm"
                disabled={busy}
                onClick={() => void onRun("remove", () => client.removeTld({ id: e.id }))}
              >
                Remove .{e.name}
              </Button>
            )}
          </div>
          {earlier && (
            <EarlierPrices
              product={{ id: e.id, name: `.${e.name}`, prices: e.prices }}
              canManage={canManage}
              onClose={() => setEarlier(false)}
            />
          )}
        </div>
      )}
    </li>
  );
}

function Cost({ name, amount }: { name: string; amount?: Parameters<typeof moneyText>[0] }) {
  return (
    <>
      <dt className="text-fg-muted">{name}</dt>
      <dd>{amount ? moneyText(amount) : "The registrar does not say"}</dd>
    </>
  );
}
