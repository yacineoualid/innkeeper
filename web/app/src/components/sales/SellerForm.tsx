// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { timestampMs } from "@bufbuild/protobuf/wkt";
import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  BankAccountSchema,
  type Currency,
  PostalAddressSchema,
  type Seller,
  SellerSchema,
  SellerService,
} from "@innkeeper/api";
import { Button, Field, Notice, PageHead, SelectField, TextArea } from "@innkeeper/ui";
import { type FormEvent, type ReactNode, useState } from "react";
import { countries } from "../../lib/countries.ts";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";
import { StepUpCancelled } from "../../lib/stepup.ts";
import { useStepUp } from "../StepUp.tsx";

/** Who sells: the business that invoices will name (ADR-0045, decision 5). */
export function SellerForm({
  canManage,
  onSaved,
}: {
  canManage: boolean;
  onSaved?: () => Promise<unknown>;
}) {
  const transport = useTransport();
  const seller = useQuery(SellerService.method.readSeller);
  const currencies = useQuery(SellerService.method.listCurrencies);
  const error = seller.error ?? currencies.error;
  const [saved, setSaved] = useState(false);
  const known = seller.data?.seller;
  return (
    <div className="flex flex-col gap-5">
      <PageHead title="Seller">
        Who sells: your bills say it, and so does the foot of your shop.
      </PageHead>
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {!error && !(known && currencies.data) && <p className="text-fg-muted">Loading…</p>}
      {known && currencies.data && (
        <div className="rounded-xl border border-line bg-surface p-5 sm:p-6">
          <SellerFields
            // Once saved, it begins anew with what the server made of it.
            key={known.updatedAt ? timestampMs(known.updatedAt) : 0}
            label="Who sells"
            button="Save who sells"
            seller={known}
            currencies={currencies.data.currencies}
            canManage={canManage}
            saved={saved}
            onEdit={() => setSaved(false)}
            save={async (wanted) => {
              await createClient(SellerService, transport).saveSeller({ seller: wanted });
            }}
            onSaved={async () => {
              setSaved(true);
              await Promise.all([seller.refetch(), onSaved?.()]);
            }}
            above={
              known.id === "" ? (
                <Notice tone="info">
                  This is what the setup asked. Put the postcode and the city into their own fields,
                  look through the rest, and save it.
                </Notice>
              ) : (
                <p className="text-sm text-fg-muted">
                  Saved {formatTime(known.updatedAt)}. An invoice keeps what was right on its day.
                </p>
              )
            }
          />
        </div>
      )}
    </div>
  );
}

/** All that a bill says of a firm. */
export function SellerFields({
  label,
  button,
  seller,
  currencies,
  canManage,
  saved = false,
  above,
  below,
  save,
  onEdit,
  onSaved,
  onCancel,
}: {
  label: string;
  button: string;
  seller: Seller;
  currencies: Currency[];
  canManage: boolean;
  /** It is as somebody saved it just now. */
  saved?: boolean;
  /** What stands before the fields, and what else there is to choose. */
  above?: ReactNode;
  below?: ReactNode;
  save: (wanted: Seller) => Promise<void>;
  onEdit?: () => void;
  onSaved: () => Promise<unknown>;
  onCancel?: () => void;
}) {
  const stepUp = useStepUp();
  const [draft, setDraft] = useState(() =>
    create(SellerSchema, {
      ...seller,
      address: seller.address ?? create(PostalAddressSchema),
      bank: seller.bank ?? create(BankAccountSchema),
    }),
  );
  // As one text: a line that is being written is a line.
  const [lines, setLines] = useState((seller.address?.lines ?? []).join("\n"));
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const address = draft.address ?? create(PostalAddressSchema);
  const bank = draft.bank ?? create(BankAccountSchema);
  function set(change: Partial<Seller>) {
    if (saved) onEdit?.();
    setDraft((d) => create(SellerSchema, { ...d, ...change }));
  }

  async function submit(event: FormEvent) {
    event.preventDefault();
    setBusy(true);
    setError(undefined);
    try {
      const wanted = { ...draft, address: { ...address, lines: lines.split("\n") } };
      await stepUp(() => save(wanted));
      await onSaved();
    } catch (e) {
      if (!(e instanceof StepUpCancelled)) setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <form onSubmit={submit} noValidate aria-label={label}>
      <fieldset disabled={!canManage} className="flex flex-col gap-5">
        <legend className="sr-only">{label}</legend>
        {above}
        <div className="grid items-start gap-3 sm:grid-cols-2">
          <Field
            label="Legal name"
            hint="As it is in the register, or your own name."
            required
            autoComplete="organization"
            value={draft.legalName}
            onChange={(e) => set({ legalName: e.target.value })}
          />
          <Field
            label="Name that people know"
            hint="If it is another one."
            value={draft.tradeName}
            onChange={(e) => set({ tradeName: e.target.value })}
          />
        </div>
        <TextArea
          label="Street and number"
          hint="Up to 3 lines."
          rows={2}
          required
          autoComplete="street-address"
          value={lines}
          onChange={(e) => {
            set({});
            setLines(e.target.value);
          }}
        />
        <div className="grid items-start gap-3 sm:grid-cols-2 lg:grid-cols-4">
          <Field
            label="Postcode"
            autoComplete="postal-code"
            value={address.postcode}
            onChange={(e) => set({ address: { ...address, postcode: e.target.value } })}
          />
          <Field
            label="City"
            required
            autoComplete="address-level2"
            value={address.city}
            onChange={(e) => set({ address: { ...address, city: e.target.value } })}
          />
          <Field
            label="State or province"
            hint="Where addresses have one."
            autoComplete="address-level1"
            value={address.region}
            onChange={(e) => set({ address: { ...address, region: e.target.value } })}
          />
          <SelectField
            label="Country"
            autoComplete="country"
            value={address.country}
            onChange={(e) => set({ address: { ...address, country: e.target.value } })}
          >
            <option value="" disabled>
              Choose…
            </option>
            {countries.map((c) => (
              <option key={c.code} value={c.code}>
                {c.name}
              </option>
            ))}
          </SelectField>
        </div>
        <div className="grid items-start gap-3 sm:grid-cols-2">
          <Field
            label="Email address for questions about bills"
            type="email"
            value={draft.email}
            onChange={(e) => set({ email: e.target.value })}
          />
          <Field
            label="Phone"
            type="tel"
            value={draft.phone}
            onChange={(e) => set({ phone: e.target.value })}
          />
          <Field
            label="Tax number"
            hint="The VAT number if you have one, such as DE123456789."
            value={draft.taxNumber}
            onChange={(e) => set({ taxNumber: e.target.value })}
          />
          <Field
            label="Registration"
            hint="The number and the register, such as HRB 12345, Amtsgericht Berlin."
            value={draft.registration}
            onChange={(e) => set({ registration: e.target.value })}
          />
        </div>
        <fieldset>
          <legend className="mb-2 text-sm font-medium">
            Bank account, for customers who pay by transfer
          </legend>
          <div className="grid items-start gap-3 sm:grid-cols-2">
            <Field
              label="IBAN or account number"
              autoComplete="off"
              value={bank.number}
              onChange={(e) => set({ bank: { ...bank, number: e.target.value } })}
            />
            <Field
              label="BIC, routing number or sort code"
              hint="Empty where the IBAN is enough."
              autoComplete="off"
              value={bank.bankCode}
              onChange={(e) => set({ bank: { ...bank, bankCode: e.target.value } })}
            />
            <Field
              label="Account holder"
              hint="If it is not the legal name."
              autoComplete="off"
              value={bank.holder}
              onChange={(e) => set({ bank: { ...bank, holder: e.target.value } })}
            />
            <Field
              label="Bank"
              autoComplete="off"
              value={bank.bankName}
              onChange={(e) => set({ bank: { ...bank, bankName: e.target.value } })}
            />
          </div>
        </fieldset>
        <div className="grid items-start gap-3 sm:grid-cols-2">
          <SelectField
            label="Currency"
            hint="New prices begin with it. Others can have prices, too."
            value={draft.currency}
            onChange={(e) => set({ currency: e.target.value })}
          >
            <option value="" disabled>
              Choose…
            </option>
            {currencies.map((c) => (
              <option key={c.code} value={c.code}>
                {c.code} – {c.name}
              </option>
            ))}
          </SelectField>
        </div>
        {below}
        {error && <Notice tone="danger">{error}</Notice>}
        {saved && <Notice tone="success">Saved.</Notice>}
        {canManage && (
          <div className="flex flex-wrap gap-2">
            <Button type="submit" variant="primary" busy={busy}>
              {button}
            </Button>
            {onCancel && (
              <Button disabled={busy} onClick={onCancel}>
                Cancel
              </Button>
            )}
          </div>
        )}
      </fieldset>
    </form>
  );
}
