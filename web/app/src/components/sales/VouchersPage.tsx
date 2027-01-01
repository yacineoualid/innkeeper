// SPDX-License-Identifier: AGPL-3.0-only

import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  type Period,
  type Product,
  ProductService,
  SellerService,
  TldService,
  type Voucher,
  VoucherKind,
  VoucherService,
} from "@innkeeper/api";
import {
  Badge,
  Button,
  Checkbox,
  ChoiceGroup,
  Dialog,
  EmptyState,
  Field,
  Notice,
  PageHead,
} from "@innkeeper/ui";
import { TicketPercent } from "lucide-react";
import { type FormEvent, useId, useState } from "react";
import { useAsked } from "../../lib/asked.ts";
import { dayOf } from "../../lib/billing.ts";
import { errorMessage } from "../../lib/errors.ts";
import { formatDate, inWords } from "../../lib/format.ts";
import { amountExample, parseAmount } from "../../lib/money.ts";
import { periods } from "../../lib/sales.ts";
import { useSide } from "../../lib/side.tsx";
import { isOver, offText, parsePercent } from "../../lib/vouchers.ts";

type Sold = Pick<Product, "id" | "name" | "prices">;

/** Codes with which somebody pays less (ADR-0051). */
export function VouchersPage({ canManage }: { canManage: boolean }) {
  const { data, error, isPending, refetch } = useQuery(VoucherService.method.listVouchers);
  // Domains are not among the products, and a voucher can make their first year cheaper.
  const products: Sold[] = [
    ...(useQuery(ProductService.method.listProducts).data?.products ?? []),
    // Only the host sells them.
    ...(useQuery(
      TldService.method.listTlds,
      {},
      { enabled: useSide().resellerId === "" },
    ).data?.tlds.map((t) => ({
      id: t.id,
      name: `Domains with .${t.name}`,
      prices: t.prices,
    })) ?? []),
  ];
  const [making, setMaking] = useState(false);
  useAsked("voucher", () => setMaking(true), canManage);
  const all = data?.vouchers ?? [];
  const live = all.filter((v) => !isOver(v));
  const over = all.filter((v) => isOver(v));
  return (
    <div className="flex flex-col gap-5">
      <PageHead
        title="Vouchers"
        actions={
          canManage &&
          data && (
            <Button variant="primary" onClick={() => setMaking(true)}>
              New voucher
            </Button>
          )
        }
      >
        Codes with which somebody pays less. {data && all.length > 0 && inUse(live.length)}
      </PageHead>
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {isPending && <p className="text-fg-muted">Loading…</p>}
      {data && all.length === 0 && (
        <EmptyState icon={<TicketPercent size={28} />} title="No vouchers yet">
          One can take a part of the price off, an amount, or the fee at the beginning.
        </EmptyState>
      )}
      {live.length > 0 && (
        <ul
          aria-label="Vouchers"
          className="divide-y divide-line rounded-xl border border-line bg-surface px-5"
        >
          {live.map((v) => (
            <Item
              key={v.id}
              voucher={v}
              products={products}
              canManage={canManage}
              onChange={refetch}
            />
          ))}
        </ul>
      )}
      {all.length > 0 && (
        <p className="text-sm text-fg-muted">
          What one promises cannot be changed: stop it, and make another.
        </p>
      )}
      {over.length > 0 && (
        <details>
          <summary className="cursor-pointer text-sm font-medium">Over ({over.length})</summary>
          <ul
            aria-label="Vouchers that are over"
            className="mt-3 divide-y divide-line rounded-xl border border-line bg-surface px-5"
          >
            {over.map((v) => (
              <Item
                key={v.id}
                voucher={v}
                products={products}
                canManage={false}
                onChange={refetch}
              />
            ))}
          </ul>
        </details>
      )}
      {making && (
        <NewVoucher
          products={products}
          onDone={async () => {
            await refetch();
            setMaking(false);
          }}
          onClose={() => setMaking(false)}
        />
      )}
    </div>
  );
}

const inUse = (n: number) =>
  n === 0 ? "None can be used now." : n === 1 ? "One can be used." : `${inWords(n)} can be used.`;

/** What it can be used for, in short sentences. */
function limits(v: Voucher, products: Sold[]): string[] {
  const out = [
    v.kind === VoucherKind.NO_FEE
      ? ""
      : v.periods === 0
        ? "For as long as they have it."
        : v.periods === 1
          ? "For the first period."
          : `For the first ${v.periods} periods.`,
  ];
  if (v.productIds.length > 0) {
    const names = v.productIds.map((id) => products.find((p) => p.id === id)?.name ?? "one gone");
    out.push(`Only for ${names.join(", ")}.`);
  }
  if (v.onlyPeriods.length > 0) {
    const names = v.onlyPeriods.map(
      (p) => periods.find((x) => x.value === p)?.label.toLowerCase() ?? "",
    );
    out.push(`Only if it is paid ${names.join(", ")}.`);
  }
  if (v.newOnly) out.push("Only for new customers.");
  if (v.holdsFrom) out.push(`From ${formatDate(v.holdsFrom)} on.`);
  if (v.holdsTo) out.push(`Until ${formatDate(v.holdsTo)}.`);
  return out.filter(Boolean);
}

function Item({
  voucher: v,
  products,
  canManage,
  onChange,
}: {
  voucher: Voucher;
  products: Sold[];
  canManage: boolean;
  onChange: () => Promise<unknown>;
}) {
  const client = createClient(VoucherService, useTransport());
  const [asking, setAsking] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  async function stop() {
    setBusy(true);
    setError(undefined);
    try {
      await client.stopVoucher({ id: v.id });
      await onChange();
    } catch (e) {
      setError(errorMessage(e));
      setBusy(false);
    }
  }
  const used = v.uses === 1 ? "Used once" : v.uses === 0 ? "Not used yet" : `Used ${v.uses} times`;
  return (
    <li className="flex flex-wrap items-start justify-between gap-x-4 gap-y-2 py-3 text-sm">
      <div className="flex min-w-0 flex-1 basis-64 flex-col gap-1">
        <p className="flex flex-wrap items-center gap-2">
          <span className="font-mono text-base font-medium break-all">{v.code}</span>{" "}
          {v.stoppedAt && <Badge tone="neutral">Stopped</Badge>}
        </p>
        <p>
          {offText(v)}. {limits(v, products).join(" ")}
        </p>
        <p className="text-fg-muted">
          {used}
          {v.mostUses > 0 && `, of ${v.mostUses}`}
          {v.note && ` · ${v.note}`}
        </p>
        {asking && (
          <p>
            {v.uses > 0
              ? "Nobody can use it any more. Who did keeps what it promised."
              : "Nobody has used it, so it is gone then."}
          </p>
        )}
        {error && <Notice tone="danger">{error}</Notice>}
      </div>
      {canManage &&
        (asking ? (
          <div className="flex gap-2">
            <Button variant="danger" busy={busy} onClick={() => void stop()}>
              Stop {v.code}
            </Button>
            <Button onClick={() => setAsking(false)}>Cancel</Button>
          </div>
        ) : (
          <Button aria-label={`Stop ${v.code}…`} onClick={() => setAsking(true)}>
            Stop…
          </Button>
        ))}
    </li>
  );
}

type Long = "first" | "some" | "always";

function NewVoucher({
  products,
  onDone,
  onClose,
}: {
  products: Sold[];
  onDone: () => Promise<unknown>;
  onClose: () => void;
}) {
  const id = useId();
  const client = createClient(VoucherService, useTransport());
  const seller = useQuery(SellerService.method.readSeller).data?.seller;
  const known = useQuery(SellerService.method.listCurrencies).data?.currencies ?? [];
  const [code, setCode] = useState("");
  const [kind, setKind] = useState(VoucherKind.PERCENT);
  const [percent, setPercent] = useState("");
  const [amount, setAmount] = useState("");
  const [currency, setCurrency] = useState("");
  const [long, setLong] = useState<Long>("first");
  const [some, setSome] = useState("3");
  const [only, setOnly] = useState<string[]>([]);
  const [paid, setPaid] = useState<Period[]>([]);
  const [newOnly, setNewOnly] = useState(false);
  const [most, setMost] = useState("");
  const [from, setFrom] = useState("");
  const [to, setTo] = useState("");
  const [note, setNote] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const offered = products.filter((p) => p.prices.length > 0);
  const currencies = [
    ...new Set(offered.flatMap((p) => p.prices.map((x) => x.amount?.currency ?? ""))),
  ].filter(Boolean);
  const inCurrency = currency || seller?.currency || currencies[0] || "EUR";
  const decimals = known.find((c) => c.code === inCurrency)?.decimals ?? 2;
  const fee = kind === VoucherKind.NO_FEE;

  async function make(event: FormEvent) {
    event.preventDefault();
    const off = kind === VoucherKind.PERCENT ? parsePercent(percent) : 0;
    if (off === undefined) return setError("Enter how many percent it takes off, such as 25.");
    const units = kind === VoucherKind.AMOUNT ? parseAmount(amount, decimals) : 0n;
    if (units === undefined || (kind === VoucherKind.AMOUNT && units <= 0n)) {
      return setError(`Enter an amount such as ${amountExample({ code: inCurrency, decimals })}.`);
    }
    const count = long === "first" || fee ? 1 : long === "always" ? 0 : Number(some);
    if (long === "some" && !fee && !(Number.isInteger(count) && count >= 1 && count <= 120)) {
      return setError("Enter a number of periods from 1 to 120.");
    }
    const uses = most.trim() === "" ? 0 : Number(most);
    if (!Number.isInteger(uses) || uses < 0 || (most.trim() !== "" && uses === 0)) {
      return setError("Enter how often it can be used, or leave that empty.");
    }
    const [first, last] = [dayOf(from), dayOf(to)];
    setBusy(true);
    setError(undefined);
    try {
      await client.createVoucher({
        voucher: {
          code,
          kind,
          percent: off,
          amount:
            kind === VoucherKind.AMOUNT ? { units, currency: inCurrency, decimals } : undefined,
          periods: count,
          productIds: only,
          onlyPeriods: paid,
          newOnly,
          mostUses: uses,
          holdsFrom: first && timestampFromDate(first),
          holdsTo: last && timestampFromDate(last),
          note,
        },
      });
      await onDone();
    } catch (e) {
      setError(errorMessage(e));
      setBusy(false);
    }
  }
  const toggle = <T,>(all: T[], one: T) =>
    all.includes(one) ? all.filter((x) => x !== one) : [...all, one];
  return (
    <Dialog
      open
      onOpenChange={(to) => !to && !busy && onClose()}
      title="New voucher"
      footer={
        <>
          <Button type="submit" form={id} variant="primary" busy={busy}>
            Make the voucher
          </Button>
          <Button onClick={onClose} disabled={busy}>
            Cancel
          </Button>
        </>
      }
    >
      <form
        id={id}
        onSubmit={(e) => void make(e)}
        noValidate
        aria-label="New voucher"
        className="flex flex-col gap-5 text-sm"
      >
        <Field
          label="Code"
          hint="3 to 32 letters, digits and hyphens. Small letters count as capital ones."
          autoComplete="off"
          autoCapitalize="characters"
          spellCheck={false}
          value={code}
          onChange={(e) => setCode(e.target.value)}
        />
        <ChoiceGroup<VoucherKind>
          legend="What it takes off"
          name="voucher-kind"
          value={kind}
          onChange={setKind}
          choices={[
            { value: VoucherKind.PERCENT, label: "A part of the price" },
            { value: VoucherKind.AMOUNT, label: "An amount" },
            { value: VoucherKind.NO_FEE, label: "The fee at the beginning" },
          ]}
        />
        {kind === VoucherKind.PERCENT && (
          <Field
            label="Percent"
            inputMode="decimal"
            autoComplete="off"
            value={percent}
            onChange={(e) => setPercent(e.target.value)}
          />
        )}
        {kind === VoucherKind.AMOUNT && (
          <div className="flex flex-wrap items-start gap-3">
            <Field
              label={`Amount in ${inCurrency}`}
              hint="Off each price. It is not used up if a price is lower."
              inputMode="decimal"
              autoComplete="off"
              value={amount}
              onChange={(e) => setAmount(e.target.value)}
            />
            {currencies.length > 1 && (
              <fieldset className="flex flex-col gap-1.5">
                <legend className="text-sm font-medium">Currency</legend>
                <div className="flex gap-3 pt-1.5">
                  {currencies.map((c) => (
                    <label key={c} className="flex items-center gap-1.5">
                      <input
                        type="radio"
                        name="voucher-currency"
                        className="accent-primary focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-focus"
                        checked={c === inCurrency}
                        onChange={() => setCurrency(c)}
                      />
                      {c}
                    </label>
                  ))}
                </div>
              </fieldset>
            )}
          </div>
        )}
        {!fee && (
          <ChoiceGroup<Long>
            legend="For how long"
            name="voucher-long"
            value={long}
            onChange={setLong}
            choices={[
              { value: "first", label: "The first period" },
              { value: "some", label: "Some periods" },
              { value: "always", label: "As long as they have it" },
            ]}
          />
        )}
        {!fee && long === "some" && (
          <Field
            label="How many periods"
            hint="The first one counts, too."
            inputMode="numeric"
            autoComplete="off"
            value={some}
            onChange={(e) => setSome(e.target.value)}
          />
        )}
        <details>
          <summary className="cursor-pointer font-medium">Limits and a note</summary>
          <div className="flex flex-col gap-5 pt-4">
            {offered.length > 0 && (
              <fieldset className="flex flex-col gap-2">
                <legend className="mb-2 font-medium">Only for these products</legend>
                {offered.map((p) => (
                  <Checkbox
                    key={p.id}
                    label={p.name}
                    checked={only.includes(p.id)}
                    onChange={() => setOnly(toggle(only, p.id))}
                  />
                ))}
                <p className="text-xs text-fg-muted">None chosen: it is for all.</p>
              </fieldset>
            )}
            <fieldset className="flex flex-col gap-2">
              <legend className="mb-2 font-medium">Only if it is paid</legend>
              {periods
                .filter((p) => offered.some((o) => o.prices.some((x) => x.period === p.value)))
                .map((p) => (
                  <Checkbox
                    key={p.value}
                    label={p.label}
                    checked={paid.includes(p.value)}
                    onChange={() => setPaid(toggle(paid, p.value))}
                  />
                ))}
              <p className="text-xs text-fg-muted">None chosen: it is for all.</p>
            </fieldset>
            <Checkbox
              label="Only for new customers"
              hint="Who has or had something here cannot use it. Somebody with a second email address looks new."
              checked={newOnly}
              onChange={(e) => setNewOnly(e.target.checked)}
            />
            <Field
              label="How often it can be used"
              hint="By all customers together. Leave it empty for no limit."
              inputMode="numeric"
              autoComplete="off"
              value={most}
              onChange={(e) => setMost(e.target.value)}
            />
            <div className="flex flex-wrap gap-3">
              <Field
                label="First day"
                type="date"
                value={from}
                onChange={(e) => setFrom(e.target.value)}
              />
              <Field
                label="Last day"
                type="date"
                value={to}
                onChange={(e) => setTo(e.target.value)}
              />
            </div>
            <Field
              label="Note"
              hint="For you and your colleagues."
              autoComplete="off"
              maxLength={300}
              value={note}
              onChange={(e) => setNote(e.target.value)}
            />
          </div>
        </details>
        {error && <Notice tone="danger">{error}</Notice>}
      </form>
    </Dialog>
  );
}
