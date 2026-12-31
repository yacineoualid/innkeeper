// SPDX-License-Identifier: AGPL-3.0-only

import { timestampDate, timestampFromDate } from "@bufbuild/protobuf/wkt";
import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  type Customer,
  HostingService,
  Period,
  type Price,
  ProductKind,
  ProductService,
  RenewalService,
  Shelf,
  type Subscription,
  SubscriptionService,
} from "@innkeeper/api";
import { Button, Card, Checkbox, Field, Notice, SelectField } from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { type FormEvent, useState } from "react";
import { dayOf, dayText } from "../../lib/billing.ts";
import { errorMessage } from "../../lib/errors.ts";
import { formatDate } from "../../lib/format.ts";
import { amountExample, decimalText, moneyText, parseAmount } from "../../lib/money.ts";
import { priceText } from "../../lib/sales.ts";
import { Permission } from "../../lib/session.ts";
import { Feature, useInstallation } from "../../lib/setup.ts";
import { useSide } from "../../lib/side.tsx";
import { plusTax } from "../../lib/taxes.ts";
import { ChangeForm, canChange } from "./ChangeIt.tsx";
import { EndIt, nameOf } from "./EndIt.tsx";
import { StaffEndIt } from "./StaffEndIt.tsx";
import { SubscriptionItem } from "./SubscriptionItem.tsx";
import { useRights, Waiting, WithdrawIt } from "./WithdrawIt.tsx";

/** What a customer has, and for those who do the billing forms to give and end it. */
export function CustomerProducts({ customer }: { customer: Customer }) {
  const sells = useInstallation().data?.features.includes(Feature.Commerce) ?? false;
  const { can } = useSide();
  const canManage = can(Permission.SalesManage);
  const queries = useQueryClient();
  const { data, error, isPending } = useQuery(
    SubscriptionService.method.listSubscriptions,
    { customerId: customer.id },
    { enabled: sells },
  );
  const renewals = useQuery(
    RenewalService.method.readRenewals,
    { customerId: customer.id },
    { enabled: sells && can(Permission.SalesRead) },
  ).data;
  const rights = useRights(customer.id, sells && canManage && can(Permission.BillingManage));
  if (!sells) return null;
  const all = data?.subscriptions ?? [];
  const now = all.filter((s) => !s.endedAt);
  const ended = all.filter((s) => s.endedAt);
  // Places, projects and products change with it.
  const changed = () => queries.invalidateQueries();
  return (
    <Card
      title="What they have"
      description={
        renewals && !renewals.automatic
          ? `The products of ${customer.name}. Bills do not come by themselves: turn them on under Bills → Renewals.`
          : `The products of ${customer.name}.`
      }
    >
      <div className="flex flex-col gap-5">
        {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
        {isPending && <p className="text-fg-muted">Loading…</p>}
        <Waiting customerId={customer.id} rights={rights} whose="theirs" />
        {data && now.length === 0 && <p className="text-fg-muted">Nothing yet.</p>}
        {renewals?.automatic && renewals.coming[0]?.billOn && renewals.coming[0].gross && (
          <p className="text-sm">
            The next bill comes on {formatDate(renewals.coming[0].billOn)}:{" "}
            <strong>{moneyText(renewals.coming[0].gross)}</strong>
            {plusTax(renewals.coming[0].plusTax) || " with tax"}.
          </p>
        )}
        {now.length > 0 && (
          <ul aria-label="What they have" className="divide-y divide-line">
            {now.map((s) => (
              <SubscriptionItem key={s.id} subscription={s} staff>
                {canManage && (
                  <>
                    <Changes customerId={customer.id} subscription={s} onChange={changed} />
                    <WithdrawIt
                      customerId={customer.id}
                      subscription={s}
                      rights={rights}
                      whose="theirs"
                    />
                  </>
                )}
              </SubscriptionItem>
            ))}
          </ul>
        )}
        {ended.length > 0 && (
          <details>
            <summary className="cursor-pointer text-sm font-medium">
              What they had ({ended.length})
            </summary>
            <ul aria-label="What they had" className="divide-y divide-line">
              {ended.map((s) => (
                <SubscriptionItem key={s.id} subscription={s} />
              ))}
            </ul>
          </details>
        )}
        {canManage && data && (
          <Give
            key={all.length}
            customer={customer}
            automatic={renewals?.automatic ?? false}
            onDone={changed}
          />
        )}
      </div>
    </Card>
  );
}

/** Reads an amount in a price's currency, or says why it is none. */
function amountIn(price: Price, text: string) {
  const { currency = "", decimals = 2 } = price.amount ?? {};
  const units = parseAmount(text, decimals);
  if (units === undefined) {
    return { error: `Enter an amount such as ${amountExample({ code: currency, decimals })}.` };
  }
  return { agreed: { units, currency, decimals } };
}

/** A form that gives a customer a product. */
function Give({
  customer,
  automatic,
  onDone,
}: {
  customer: Customer;
  /** Bills come by themselves here. */
  automatic: boolean;
  onDone: () => Promise<unknown>;
}) {
  const client = createClient(SubscriptionService, useTransport());
  const products = useQuery(ProductService.method.listProducts);
  const accounts = useQuery(HostingService.method.listAccounts).data?.accounts ?? [];
  const [productId, setProductId] = useState("");
  const [priceId, setPriceId] = useState("");
  const [projectId, setProjectId] = useState("");
  const [another, setAnother] = useState(false);
  const [bill, setBill] = useState(true);
  const [amount, setAmount] = useState("");
  const [voucher, setVoucher] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const offered = (products.data?.products ?? []).filter(
    (p) =>
      p.kind !== ProductKind.DOMAIN &&
      [Shelf.ON_SALE, Shelf.ON_REQUEST].includes(p.shelf) &&
      p.prices.length > 0,
  );
  const product = offered.find((p) => p.id === productId);
  const price = product?.prices.find((p) => p.id === priceId) ?? product?.prices[0];
  const theirs = accounts.filter((a) => a.customerId === customer.id);
  const forProject =
    product !== undefined && ![ProductKind.OTHER, ProductKind.RESELLING].includes(product.kind);

  async function give(event: FormEvent) {
    event.preventDefault();
    if (!product || !price) return setError("Choose a product.");
    const other = another ? amountIn(price, amount) : { agreed: undefined };
    if ("error" in other) return setError(other.error);
    setBusy(true);
    setError(undefined);
    try {
      await client.startSubscription({
        customerId: customer.id,
        productId: product.id,
        priceId: price.id,
        projectId: forProject ? projectId : "",
        agreed: other.agreed,
        withoutBill: !bill,
        voucher: another ? "" : voucher,
      });
      await onDone();
    } catch (e) {
      setError(errorMessage(e));
      setBusy(false);
    }
  }

  if (products.data && offered.length === 0) {
    return (
      <Notice tone="info">
        There is nothing to give them yet: make{" "}
        <Link to="/console/sales/{-$section}" className="font-medium underline">
          products with prices
        </Link>
        , on sale or on request.
      </Notice>
    );
  }
  return (
    <form
      onSubmit={give}
      noValidate
      aria-label="Give them a product"
      className="flex flex-col gap-4 rounded-md border border-line p-3"
    >
      <h3 className="text-sm font-medium">Give them a product</h3>
      <div className="grid items-start gap-3 sm:grid-cols-2 lg:grid-cols-3">
        <SelectField
          label="Product"
          value={productId}
          onChange={(e) => {
            setProductId(e.target.value);
            setPriceId("");
            setProjectId("");
          }}
        >
          <option value="" disabled>
            Choose…
          </option>
          {offered.map((p) => (
            <option key={p.id} value={p.id}>
              {p.name}
            </option>
          ))}
        </SelectField>
        {product && (
          <SelectField label="Price" value={price?.id} onChange={(e) => setPriceId(e.target.value)}>
            {product.prices.map((p) => (
              <option key={p.id} value={p.id}>
                {priceText(p)}
              </option>
            ))}
          </SelectField>
        )}
        {forProject && (
          <SelectField
            label={product.kind === ProductKind.EXTRA ? "For the project" : "Project"}
            hint={
              product.kind === ProductKind.EXTRA
                ? undefined
                : `One that is there gets the plan ${product.planName}.`
            }
            value={projectId}
            onChange={(e) => setProjectId(e.target.value)}
          >
            <option value="" disabled={product.kind === ProductKind.EXTRA}>
              {product.kind === ProductKind.EXTRA ? "Choose…" : "They make a new one"}
            </option>
            {theirs.map((a) => (
              <option key={a.id} value={a.id}>
                {a.name}
              </option>
            ))}
          </SelectField>
        )}
      </div>
      {product && (
        <Checkbox
          label="We agreed on another amount"
          checked={another}
          onChange={(e) => setAnother(e.target.checked)}
        />
      )}
      {product && another && (
        <Field
          label={`Amount in ${price?.amount?.currency}`}
          inputMode="decimal"
          autoComplete="off"
          className="sm:max-w-60"
          value={amount}
          onChange={(e) => setAmount(e.target.value)}
        />
      )}
      {product && !another && (
        <Field
          label="Voucher"
          hint="You can leave it empty."
          autoComplete="off"
          className="sm:max-w-60"
          value={voucher}
          onChange={(e) => setVoucher(e.target.value)}
        />
      )}
      {product && automatic && (
        <Checkbox
          label="Bill it now, and before each new period"
          hint="Without it, nothing is billed until you say until when it is paid."
          checked={bill}
          onChange={(e) => setBill(e.target.checked)}
        />
      )}
      {error && <Notice tone="danger">{error}</Notice>}
      <div>
        <Button type="submit" variant="primary" busy={busy}>
          Give it to {customer.name}
        </Button>
      </div>
    </form>
  );
}

/** Another price for something that a customer has, and its end. */
function Changes({
  customerId,
  subscription: s,
  onChange,
}: {
  customerId: string;
  subscription: Subscription;
  onChange: () => Promise<unknown>;
}) {
  const client = createClient(SubscriptionService, useTransport());
  const renewals = createClient(RenewalService, useTransport());
  const [mode, setMode] = useState<"view" | "price" | "until" | "change" | "end">("view");
  const [until, setUntil] = useState(() => (s.billedTo ? dayText(timestampDate(s.billedTo)) : ""));
  const [amount, setAmount] = useState(() =>
    s.agreed ? decimalText(s.agreed.units, s.agreed.decimals ?? 2) : "",
  );
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const name = nameOf(s);

  async function run(what: () => Promise<unknown>) {
    setBusy(true);
    setError(undefined);
    try {
      await what();
      await onChange();
      setMode("view");
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }
  function agree(event: FormEvent) {
    event.preventDefault();
    if (!s.price) return;
    const other = amount.trim() === "" ? { agreed: undefined } : amountIn(s.price, amount);
    if ("error" in other) return setError(other.error);
    void run(() => client.agreePrice({ subscriptionId: s.id, agreed: other.agreed }));
  }
  function say(event: FormEvent) {
    event.preventDefault();
    const day = dayOf(until);
    if (!day) return setError("Enter the last day that is paid.");
    void run(() =>
      renewals.setBilledTo({ subscriptionId: s.id, billedTo: timestampFromDate(day) }),
    );
  }
  const cancel = (
    <Button onClick={() => setMode("view")} disabled={busy}>
      Cancel
    </Button>
  );
  if (mode === "view") {
    return (
      <div className="flex flex-wrap gap-2">
        <Button onClick={() => setMode("price")} aria-label={`Agree on a price for ${name}`}>
          Agree on a price…
        </Button>
        {s.price && s.price.period !== Period.ONCE && (
          <Button onClick={() => setMode("until")} aria-label={`Billed until… for ${name}`}>
            Billed until…
          </Button>
        )}
        {canChange(s) && (
          <Button onClick={() => setMode("change")} aria-label={`Change… ${name}`}>
            Change…
          </Button>
        )}
        {!s.endsOn && (
          <Button onClick={() => setMode("end")} aria-label={`End… ${name}`}>
            End…
          </Button>
        )}
        {s.endsOn && <EndIt customerId={customerId} subscription={s} />}
      </div>
    );
  }
  if (mode === "price") {
    return (
      <form
        onSubmit={agree}
        noValidate
        aria-label={`Price of ${name}`}
        className="flex flex-col gap-3 rounded-md border border-line p-3"
      >
        <Field
          label={`Amount in ${s.price?.amount?.currency}`}
          hint={`Empty for the price at which they took it: ${s.price && priceText(s.price)}.`}
          inputMode="decimal"
          autoComplete="off"
          value={amount}
          onChange={(e) => setAmount(e.target.value)}
        />
        {error && <Notice tone="danger">{error}</Notice>}
        <div className="flex flex-wrap gap-2">
          <Button type="submit" variant="primary" busy={busy}>
            Save the price
          </Button>
          {cancel}
        </div>
      </form>
    );
  }
  if (mode === "until") {
    return (
      <form
        onSubmit={say}
        noValidate
        aria-label={`Until when ${name} is billed`}
        className="flex flex-col gap-3 rounded-md border border-line p-3"
      >
        <Field
          label="Last day that is paid"
          hint="The next period begins on the day after, on the same day of each month."
          type="date"
          className="sm:max-w-60"
          value={until}
          onChange={(e) => setUntil(e.target.value)}
        />
        {error && <Notice tone="danger">{error}</Notice>}
        <div className="flex flex-wrap gap-2">
          <Button type="submit" variant="primary" busy={busy}>
            Save the day
          </Button>
          {cancel}
        </div>
      </form>
    );
  }
  if (mode === "change") {
    return (
      <ChangeForm
        customerId={customerId}
        subscription={s}
        staff
        onDone={async () => {
          await onChange();
          setMode("view");
        }}
        onCancel={() => setMode("view")}
      />
    );
  }
  return (
    <StaffEndIt
      customerId={customerId}
      subscription={s}
      onDone={async () => {
        await onChange();
        setMode("view");
      }}
      onCancel={() => setMode("view")}
    />
  );
}
