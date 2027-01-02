// SPDX-License-Identifier: AGPL-3.0-only

import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { type ReadTaxesResponse, TaxService, type TaxSettings, TaxStatus } from "@innkeeper/api";
import { Button, Checkbox, ChoiceGroup, Dialog, Field, Notice, SelectField } from "@innkeeper/ui";
import { type FormEvent, type ReactNode, useId, useState } from "react";
import { countries } from "../../lib/countries.ts";
import { errorMessage } from "../../lib/errors.ts";
import { countryName, inSentence, parseRate, taxStatuses } from "../../lib/taxes.ts";

interface Props {
  taxes: ReadTaxesResponse;
  onDone: () => Promise<unknown>;
  onClose: () => void;
}

/** A window that changes one thing of what the seller said, and leaves the rest as it is. */
function Change({
  taxes,
  title,
  description,
  change,
  children,
  onDone,
  onClose,
}: Props & {
  title: string;
  description?: string;
  change: () => Partial<Pick<TaxSettings, "status" | "oneStop" | "elsewhere" | "note">>;
  children: ReactNode;
}) {
  const id = useId();
  const transport = useTransport();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  async function save(event: FormEvent) {
    event.preventDefault();
    setBusy(true);
    setError(undefined);
    try {
      const was = taxes.settings;
      const settings = {
        status: was?.status || TaxStatus.REGISTERED,
        oneStop: was?.oneStop ?? false,
        elsewhere: was?.elsewhere ?? [],
        note: was?.note ?? "",
        ...change(),
      };
      await createClient(TaxService, transport).saveTaxes({ settings });
      await onDone();
    } catch (e) {
      setError(errorMessage(e));
      setBusy(false);
    }
  }
  return (
    <Dialog
      open
      onOpenChange={(to) => !to && !busy && onClose()}
      title={title}
      description={description}
      footer={
        <>
          <Button type="submit" form={id} variant="primary" busy={busy}>
            Save
          </Button>
          <Button onClick={onClose} disabled={busy}>
            Cancel
          </Button>
        </>
      }
    >
      <form
        id={id}
        onSubmit={(e) => void save(e)}
        noValidate
        aria-label={title}
        className="flex flex-col gap-5"
      >
        {children}
        {error && <Notice tone="danger">{error}</Notice>}
      </form>
    </Dialog>
  );
}

/** How the seller stands with the tax office at home. */
export function AtHomeForm(props: Props) {
  const { taxes } = props;
  const was = taxes.settings;
  const [status, setStatus] = useState<TaxStatus>(was?.status || TaxStatus.REGISTERED);
  const [note, setNote] = useState(was?.note || taxes.usualNote);
  return (
    <Change
      {...props}
      title="How you stand with the tax office"
      description={`In ${inSentence(taxes.country)}, where you are.`}
      change={() => ({ status, note: status === TaxStatus.SMALL ? note : "" })}
    >
      <ChoiceGroup
        legend="How you stand at home"
        hideLegend
        name="tax-status"
        choices={taxStatuses}
        value={status}
        onChange={setStatus}
      />
      {status === TaxStatus.SMALL && (
        <Field
          label="What your invoices say about it"
          hint={
            taxes.usualNote
              ? "The law wants a sentence like this. Its words change, so look it up."
              : "The law of your country says what has to be there."
          }
          maxLength={300}
          value={note}
          onChange={(e) => setNote(e.target.value)}
        />
      )}
    </Change>
  );
}

/** Whether the seller hands over the tax of other EU countries through the One-Stop-Shop. */
export function OneStopForm(props: Props) {
  const { taxes } = props;
  const [oneStop, setOneStop] = useState(taxes.settings?.oneStop ?? false);
  return (
    <Change
      {...props}
      title="Consumers in the EU"
      description="With the One-Stop-Shop, you hand over the tax of all EU countries at one tax office, once a quarter."
      change={() => ({ oneStop })}
    >
      <Checkbox
        label="I am in the One-Stop-Shop of the EU"
        hint={
          taxes.inEu
            ? "Consumers in other EU countries pay the tax of their country. Without it, they pay yours, which is right up to 10,000 euros of such sales a year. A small enterprise should ask before it registers: it is no longer let off there."
            : "Consumers in the EU pay the tax of their country, from the first sale on."
        }
        checked={oneStop}
        onChange={(e) => setOneStop(e.target.checked)}
      />
    </Change>
  );
}

/** Other countries in which the seller is registered. */
export function ElsewhereForm(props: Props) {
  const { taxes } = props;
  const [all, setAll] = useState<string[]>(taxes.settings?.elsewhere ?? []);
  return (
    <Change
      {...props}
      title="Where else you are registered"
      description="Such as the United Kingdom, Switzerland or Norway. Consumers there pay that country's tax."
      change={() => ({ elsewhere: all })}
    >
      {all.length > 0 && (
        <ul aria-label="Where you are registered" className="divide-y divide-line text-sm">
          {all.map((c) => (
            <li key={c} className="flex items-center justify-between gap-3 py-2 first:pt-0">
              {countryName(c)}
              <Button
                size="sm"
                aria-label={`Take away ${countryName(c)}`}
                onClick={() => setAll(all.filter((o) => o !== c))}
              >
                Take away
              </Button>
            </li>
          ))}
        </ul>
      )}
      <SelectField
        label={all.length === 0 ? "Country" : "One more country"}
        value=""
        onChange={(e) => setAll([...all, e.target.value].sort())}
      >
        <option value="" disabled>
          Add a country…
        </option>
        {countries
          .filter((c) => c.code !== taxes.country && !all.includes(c.code))
          .map((c) => (
            <option key={c.code} value={c.code}>
              {c.name}
            </option>
          ))}
      </SelectField>
    </Change>
  );
}

/** A rate that the seller enters. */
export function AddRate({
  onDone,
  onClose,
}: {
  onDone: () => Promise<unknown>;
  onClose: () => void;
}) {
  const id = useId();
  const transport = useTransport();
  const [country, setCountry] = useState("");
  const [region, setRegion] = useState("");
  const [name, setName] = useState("VAT");
  const [rate, setRate] = useState("");
  const [from, setFrom] = useState("");
  const [firms, setFirms] = useState(true);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();

  async function add(event: FormEvent) {
    event.preventDefault();
    const value = parseRate(rate);
    if (value === undefined) return setError("Enter the rate in percent, such as 25.5.");
    setBusy(true);
    setError(undefined);
    try {
      await createClient(TaxService, transport).addTaxRate({
        rate: {
          country,
          region,
          name,
          rate: value,
          firms,
          holdsFrom: from ? timestampFromDate(new Date(`${from}T00:00:00Z`)) : undefined,
        },
      });
      await onDone();
    } catch (e) {
      setError(errorMessage(e));
      setBusy(false);
    }
  }

  return (
    <Dialog
      open
      onOpenChange={(to) => !to && !busy && onClose()}
      title="A rate of your own"
      footer={
        <>
          <Button type="submit" form={id} variant="primary" busy={busy}>
            Add rate
          </Button>
          <Button onClick={onClose} disabled={busy}>
            Cancel
          </Button>
        </>
      }
    >
      <form
        id={id}
        onSubmit={(e) => void add(e)}
        noValidate
        aria-label="New rate"
        className="flex flex-col gap-4"
      >
        <div className="grid items-start gap-4 sm:grid-cols-2">
          <SelectField label="Country" value={country} onChange={(e) => setCountry(e.target.value)}>
            <option value="" disabled>
              Choose…
            </option>
            {countries.map((c) => (
              <option key={c.code} value={c.code}>
                {c.name}
              </option>
            ))}
          </SelectField>
          <Field
            label="State or province"
            hint="Empty for the whole country."
            value={region}
            onChange={(e) => setRegion(e.target.value)}
          />
          <Field
            label="What it is called"
            hint="Such as VAT, GST or Sales tax."
            value={name}
            onChange={(e) => setName(e.target.value)}
          />
          <Field
            label="Rate in percent"
            inputMode="decimal"
            autoComplete="off"
            value={rate}
            onChange={(e) => setRate(e.target.value)}
          />
          <Field
            label="Holds from"
            hint="Empty for today."
            type="date"
            value={from}
            onChange={(e) => setFrom(e.target.value)}
          />
        </div>
        <Checkbox
          label="Firms pay it, too"
          checked={firms}
          onChange={(e) => setFirms(e.target.checked)}
        />
        {error && <Notice tone="danger">{error}</Notice>}
      </form>
    </Dialog>
  );
}
