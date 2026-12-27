// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  type BillingSettings,
  BillingSettingsService,
  type Invoice,
  InvoiceService,
  InvoiceState,
} from "@innkeeper/api";
import { Button, Card, Field, Notice, SelectField, TextArea } from "@innkeeper/ui";
import { type FormEvent, useState } from "react";
import { invoiceStates, languageName, paperLanguages } from "../../lib/billing.ts";
import { errorMessage } from "../../lib/errors.ts";
import { TimeZones } from "../panel/TimeZones.tsx";
import { CountryRuleNotice } from "./CountryRule.tsx";
import { InvoiceTable } from "./InvoiceTable.tsx";

/** All customers' bills, and how they are numbered (ADR-0047). */
export function BillsPage({ canManage }: { canManage: boolean }) {
  return (
    <>
      <CountryRuleNotice />
      <All />
      <Numbers canManage={canManage} />
    </>
  );
}

function All() {
  const transport = useTransport();
  const [state, setState] = useState(InvoiceState.UNSPECIFIED);
  const [search, setSearch] = useState("");
  const first = useQuery(InvoiceService.method.listAllInvoices, { state, search });
  // The pages after the first, for this state and these words.
  const [more, setMore] = useState<{ of: string; invoices: Invoice[]; more: boolean }>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const of = `${state} ${search}`;
  const rest = more?.of === of ? more : undefined;
  const invoices = [...(first.data?.invoices ?? []), ...(rest?.invoices ?? [])];
  const hasMore = rest ? rest.more : (first.data?.more ?? false);

  async function load() {
    const last = invoices.at(-1);
    if (!last) return;
    setBusy(true);
    setError(undefined);
    try {
      const next = await createClient(InvoiceService, transport).listAllInvoices({
        state,
        search,
        after: last.id,
      });
      setMore({
        of,
        invoices: [...(rest?.invoices ?? []), ...next.invoices],
        more: next.more,
      });
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Card
      title="Bills"
      description="Those of all customers, the newest first. A new one is written on the customer's page."
    >
      <div className="flex flex-col gap-4">
        <div className="grid grid-cols-1 items-start gap-3 sm:grid-cols-2">
          <Field
            label="Search"
            hint="A number, or a customer's name."
            type="search"
            value={search}
            onChange={(e) => setSearch(e.target.value)}
          />
          <SelectField
            label="Which"
            value={state}
            onChange={(e) => setState(Number(e.target.value))}
          >
            <option value={InvoiceState.UNSPECIFIED}>All</option>
            {invoiceStates.map((s) => (
              <option key={s.value} value={s.value}>
                {s.label}
              </option>
            ))}
          </SelectField>
        </div>
        {first.error && <Notice tone="danger">{errorMessage(first.error)}</Notice>}
        {first.isPending && <p className="text-fg-muted">Loading…</p>}
        {first.data && invoices.length === 0 && (
          <p className="text-fg-muted">{search || state ? "None of these." : "None yet."}</p>
        )}
        {invoices.length > 0 && (
          <InvoiceTable invoices={invoices} label="Bills" area="console" withCustomer />
        )}
        {error && <Notice tone="danger">{error}</Notice>}
        {hasMore && (
          <div>
            <Button busy={busy} onClick={() => void load()}>
              Show more
            </Button>
          </div>
        )}
      </div>
    </Card>
  );
}

function Numbers({ canManage }: { canManage: boolean }) {
  const { data, refetch } = useQuery(BillingSettingsService.method.readBillingSettings);
  const [changing, setChanging] = useState(false);
  const s = data?.settings;
  if (!s) return null;
  return (
    <Card title="How bills are made">
      {changing ? (
        <NumbersForm
          settings={s}
          onDone={async () => {
            await refetch();
            setChanging(false);
          }}
          onCancel={() => setChanging(false)}
        />
      ) : (
        <div className="flex flex-col gap-3 text-sm">
          <p>
            The next bill is <strong>{s.invoices?.example}</strong>, and the next credit note{" "}
            <strong>{s.creditNotes?.example}</strong>. Customers have {s.dueDays} days to pay, and
            read bills in {languageName(s.language)} if they choose nothing else.
          </p>
          {s.footer && <p className="whitespace-pre-line text-fg-muted">{s.footer}</p>}
          {canManage && (
            <div>
              <Button onClick={() => setChanging(true)}>Change…</Button>
            </div>
          )}
        </div>
      )}
    </Card>
  );
}

function NumbersForm({
  settings,
  onDone,
  onCancel,
}: {
  settings: BillingSettings;
  onDone: () => Promise<unknown>;
  onCancel: () => void;
}) {
  const transport = useTransport();
  const [draft, setDraft] = useState({
    invoices: settings.invoices?.prefix ?? "",
    invoicesNext: String(settings.invoices?.next ?? 1n),
    credits: settings.creditNotes?.prefix ?? "",
    creditsNext: String(settings.creditNotes?.next ?? 1n),
    digits: String(settings.invoices?.digits ?? 4),
    dueDays: String(settings.dueDays),
    footer: settings.footer,
    language: settings.language || "en",
    timeZone: settings.timeZone,
  });
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const set = (change: Partial<typeof draft>) => setDraft((d) => ({ ...d, ...change }));

  async function save(event: FormEvent) {
    event.preventDefault();
    const numbers = [draft.invoicesNext, draft.creditsNext, draft.digits, draft.dueDays];
    if (numbers.some((n) => !/^\d{1,9}$/.test(n.trim()))) {
      return setError("Enter whole numbers.");
    }
    setBusy(true);
    setError(undefined);
    const digits = Number(draft.digits);
    try {
      await createClient(BillingSettingsService, transport).saveBillingSettings({
        settings: {
          invoices: { prefix: draft.invoices, digits, next: BigInt(draft.invoicesNext.trim()) },
          creditNotes: { prefix: draft.credits, digits, next: BigInt(draft.creditsNext.trim()) },
          dueDays: Number(draft.dueDays),
          footer: draft.footer,
          language: draft.language,
          timeZone: draft.timeZone,
        },
      });
      await onDone();
    } catch (e) {
      setError(errorMessage(e));
      setBusy(false);
    }
  }

  return (
    <form
      onSubmit={save}
      noValidate
      aria-label="How bills are made"
      className="flex flex-col gap-4"
    >
      <p className="text-sm text-fg-muted">
        Numbers follow each other without a gap. With {"{year}"} in the words before them, they
        begin at one again each year.
      </p>
      <div className="grid grid-cols-1 items-start gap-3 sm:grid-cols-2">
        <Field
          label="Before a bill's number"
          value={draft.invoices}
          onChange={(e) => set({ invoices: e.target.value })}
        />
        <Field
          label="Next bill"
          inputMode="numeric"
          value={draft.invoicesNext}
          onChange={(e) => set({ invoicesNext: e.target.value })}
        />
        <Field
          label="Before a credit note's number"
          value={draft.credits}
          onChange={(e) => set({ credits: e.target.value })}
        />
        <Field
          label="Next credit note"
          inputMode="numeric"
          value={draft.creditsNext}
          onChange={(e) => set({ creditsNext: e.target.value })}
        />
        <Field
          label="Digits at least"
          inputMode="numeric"
          value={draft.digits}
          onChange={(e) => set({ digits: e.target.value })}
        />
        <Field
          label="Days to pay"
          inputMode="numeric"
          value={draft.dueDays}
          onChange={(e) => set({ dueDays: e.target.value })}
        />
        <SelectField
          label="Language"
          hint="For customers who did not choose one."
          value={draft.language}
          onChange={(e) => set({ language: e.target.value })}
        >
          {paperLanguages.map((l) => (
            <option key={l.code} value={l.code}>
              {l.name}
            </option>
          ))}
        </SelectField>
        <Field
          label="Time zone"
          hint="It decides which day a bill has. Empty for that of your country."
          list="ik-time-zones"
          autoComplete="off"
          spellCheck={false}
          value={draft.timeZone}
          onChange={(e) => set({ timeZone: e.target.value })}
        />
        <TimeZones />
      </div>
      <TextArea
        label="At the end of each bill"
        hint="Such as a word of thanks. May be empty."
        rows={3}
        maxLength={1000}
        value={draft.footer}
        onChange={(e) => set({ footer: e.target.value })}
      />
      {error && <Notice tone="danger">{error}</Notice>}
      <div className="flex flex-wrap gap-2">
        <Button type="submit" variant="primary" busy={busy}>
          Save
        </Button>
        <Button onClick={onCancel} disabled={busy}>
          Cancel
        </Button>
      </div>
    </form>
  );
}
