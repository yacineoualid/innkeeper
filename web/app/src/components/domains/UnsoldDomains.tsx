// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { CustomerService, type Price, SoldDomainService, type UnsoldDomain } from "@innkeeper/api";
import { Button, Card, Checkbox, Field, Notice, SelectField } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { type FormEvent, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatDate, formatTime, sentence } from "../../lib/format.ts";
import { amountExample, moneyText, parseAmount } from "../../lib/money.ts";
import { registrarInfo } from "../../lib/registrars.ts";

/** How many are shown at once: with more, somebody looks for one. */
const SHOWN = 20;

/** Domains that the host has at a registrar, and that no customer has here (ADR-0053, decision 27). */
export function UnsoldDomains({
  canManage,
  onGiven,
}: {
  canManage: boolean;
  onGiven: () => Promise<unknown>;
}) {
  const client = createClient(SoldDomainService, useTransport());
  const { data, error, refetch } = useQuery(SoldDomainService.method.listUnsoldDomains, {});
  const [text, setText] = useState("");
  const [all, setAll] = useState(false);
  const [looking, setLooking] = useState(false);
  const [problem, setProblem] = useState<string>();
  const [given, setGiven] = useState<{ id: string; name: string; customerId: string }>();
  if (error) return <Notice tone="danger">{errorMessage(error)}</Notice>;
  if (!data) return null;

  async function look() {
    setLooking(true);
    setProblem(undefined);
    try {
      await client.lookForUnsoldDomains({});
      await refetch();
    } catch (e) {
      setProblem(errorMessage(e));
    } finally {
      setLooking(false);
    }
  }

  const what = text.trim().toLowerCase();
  const fits = data.domains.filter((d) => !what || d.name.includes(what));
  const open = fits.filter((d) => !d.own);
  const own = fits.filter((d) => d.own);
  const shown = all ? open : open.slice(0, SHOWN);
  const list = (label: string, domains: UnsoldDomain[]) => (
    <ul aria-label={label} className="divide-y divide-line">
      {domains.map((d) => (
        <Item
          key={`${d.registrarId} ${d.name}`}
          domain={d}
          canManage={canManage}
          onChange={refetch}
          onGiven={async (id, customerId) => {
            setGiven({ id, name: d.name, customerId });
            await Promise.all([refetch(), onGiven()]);
          }}
        />
      ))}
    </ul>
  );
  return (
    <Card
      title="In your account, and not in Innkeeper"
      description="Domains that you have at your registrar, and that no customer has here. Innkeeper looks for them once a day."
    >
      <div className="flex flex-col gap-5 text-sm">
        <div className="flex flex-wrap items-center gap-3">
          {canManage && (
            <Button busy={looking} onClick={() => void look()}>
              Look now
            </Button>
          )}
          <p className="text-fg-muted">
            {data.lookedAt ? `Looked on ${formatTime(data.lookedAt)}.` : "Nobody has looked yet."}
            {data.lookedAt && data.domains.length === 0 && " There are none."}
          </p>
        </div>
        {problem && <Notice tone="danger">{problem}</Notice>}
        {given && (
          <Notice tone="success">
            {given.name} is with your customer now.{" "}
            <Link
              to="/panel/domains/$customerId/$domainId"
              params={{ customerId: given.customerId, domainId: given.id }}
              className="underline underline-offset-4"
            >
              Go to its page
            </Link>
          </Notice>
        )}
        {data.domains.length > 10 && (
          <Field
            label="Find one of them"
            type="search"
            autoComplete="off"
            value={text}
            onChange={(e) => setText(e.target.value)}
          />
        )}
        {data.domains.length > 0 && fits.length === 0 && (
          <p className="text-fg-muted">Nothing fits.</p>
        )}
        {open.length > 0 && list("Domains that nobody has", shown)}
        {shown.length < open.length && (
          <div>
            <Button onClick={() => setAll(true)}>Show all {open.length}</Button>
          </div>
        )}
        {own.length > 0 && (
          <details>
            <summary className="cursor-pointer font-medium">Your own ({own.length})</summary>
            {list("Your own", own)}
          </details>
        )}
      </div>
    </Card>
  );
}

function Item({
  domain: d,
  canManage,
  onChange,
  onGiven,
}: {
  domain: UnsoldDomain;
  canManage: boolean;
  onChange: () => Promise<unknown>;
  onGiven: (id: string, customerId: string) => Promise<void>;
}) {
  const client = createClient(SoldDomainService, useTransport());
  const [gives, setGives] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();

  async function mark(own: boolean) {
    setBusy(true);
    setError(undefined);
    try {
      await client.saveUnsoldDomain({ registrarId: d.registrarId, name: d.name, own });
      await onChange();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  const facts = [
    d.endsAt && `until ${formatDate(d.endsAt)}`,
    `at ${registrarInfo(d.registrar).name}${d.trial ? ", for trying out" : ""}`,
    d.customerName && `its name is in a project of ${d.customerName}`,
  ].filter(Boolean);
  return (
    <li className="flex flex-col gap-2 py-3">
      <span className="font-medium break-all">{d.name}</span>
      <p className="break-words text-fg-muted">{sentence(facts.join(", "))}</p>
      {error && <Notice tone="danger">{error}</Notice>}
      {canManage && !gives && (
        <div className="flex flex-wrap gap-3">
          {!d.own && (
            <Button
              disabled={busy}
              aria-label={`Give to a customer…: ${d.name}`}
              onClick={() => setGives(true)}
            >
              Give to a customer…
            </Button>
          )}
          <Button
            busy={busy}
            aria-label={`${d.own ? "Somebody can have it" : "It is our own"}: ${d.name}`}
            onClick={() => void mark(!d.own)}
          >
            {d.own ? "Somebody can have it" : "It is our own"}
          </Button>
        </div>
      )}
      {gives && <Give domain={d} onCancel={() => setGives(false)} onGiven={onGiven} />}
    </li>
  );
}

const priceText = (p: Price) =>
  `${p.amount ? moneyText(p.amount) : ""} a year, ${p.taxIncluded ? "with" : "without"} tax`;

/** Gives one to a customer: whose it is to be, and what each further year costs them. */
function Give({
  domain: d,
  onCancel,
  onGiven,
}: {
  domain: UnsoldDomain;
  onCancel: () => void;
  onGiven: (id: string, customerId: string) => Promise<void>;
}) {
  const client = createClient(SoldDomainService, useTransport());
  const customers = useQuery(CustomerService.method.listCustomers).data?.customers ?? [];
  const [customerId, setCustomerId] = useState(d.customerId);
  const [priceId, setPriceId] = useState(d.prices[0]?.id ?? "");
  const [another, setAnother] = useState(false);
  const [amount, setAmount] = useState("");
  const [tell, setTell] = useState(true);
  const [tried, setTried] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const ending = d.name.slice(d.name.indexOf(".") + 1);
  if (d.prices.length === 0) {
    return (
      <div className="flex flex-col items-start gap-3">
        <Notice tone="warning">
          The ending .{ending} has no price here. Add it under Endings first, with its price. It
          need not be on sale.
        </Notice>
        <Button onClick={onCancel}>Cancel</Button>
      </div>
    );
  }
  const price = d.prices.find((p) => p.id === priceId);
  const currency = price?.amount?.currency ?? "";
  const decimals = price?.amount?.decimals ?? 2;
  const units = another ? parseAmount(amount, decimals) : undefined;
  const badAmount = another && units === undefined;

  async function give(event: FormEvent) {
    event.preventDefault();
    if (busy) return;
    setTried(true);
    if (!customerId || !price || badAmount) return;
    setBusy(true);
    setError(undefined);
    try {
      const { id } = await client.giveUnsoldDomain({
        registrarId: d.registrarId,
        name: d.name,
        customerId,
        priceId,
        agreed: units === undefined ? undefined : { units, currency, decimals },
        tell,
      });
      await onGiven(id, customerId);
    } catch (e) {
      setError(errorMessage(e));
      setBusy(false);
    }
  }

  return (
    <form
      aria-label={`Give ${d.name} to a customer`}
      noValidate
      onSubmit={give}
      className="flex flex-col gap-4 rounded-md border border-line p-4"
    >
      <div className="grid grid-cols-1 items-start gap-4 sm:grid-cols-2">
        <SelectField
          label="Customer"
          value={customerId}
          error={tried && !customerId ? "Choose whose it is." : undefined}
          onChange={(e) => setCustomerId(e.target.value)}
        >
          <option value="" disabled>
            Choose…
          </option>
          {customers.map((c) => (
            <option key={c.id} value={c.id}>
              {c.name}
            </option>
          ))}
        </SelectField>
        <SelectField label="Price" value={priceId} onChange={(e) => setPriceId(e.target.value)}>
          {d.prices.map((p) => (
            <option key={p.id} value={p.id}>
              {priceText(p)}
            </option>
          ))}
        </SelectField>
      </div>
      <Checkbox
        label="We agreed on another amount"
        checked={another}
        onChange={(e) => setAnother(e.target.checked)}
      />
      {another && (
        <Field
          label={`Amount a year in ${currency}`}
          inputMode="decimal"
          autoComplete="off"
          className="sm:max-w-60"
          error={
            tried && badAmount
              ? `Enter an amount such as ${amountExample({ code: currency, decimals })}.`
              : undefined
          }
          value={amount}
          onChange={(e) => setAmount(e.target.value)}
        />
      )}
      <Checkbox
        label="Write to them that they have it in their panel"
        checked={tell}
        onChange={(e) => setTell(e.target.checked)}
      />
      <p className="text-fg-muted">
        It counts as paid until {d.endsAt ? formatDate(d.endsAt) : "its end"}. The first bill is for
        the year after that, and comes 30 days before.
      </p>
      {error && <Notice tone="danger">{error}</Notice>}
      <div className="flex flex-wrap gap-3">
        <Button type="submit" variant="primary" busy={busy}>
          Give it to them
        </Button>
        <Button disabled={busy} onClick={onCancel}>
          Cancel
        </Button>
      </div>
    </form>
  );
}
