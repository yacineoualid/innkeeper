// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { timestampMs } from "@bufbuild/protobuf/wkt";
import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  type Buyer,
  BuyerSchema,
  BuyerService,
  NumberState,
  PostalAddressSchema,
} from "@innkeeper/api";
import {
  Aside,
  Badge,
  Button,
  Card,
  ChoiceGroup,
  Field,
  Notice,
  SelectField,
  TextArea,
} from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { type FormEvent, useState } from "react";
import { languageName, paperLanguages } from "../../lib/billing.ts";
import { countries } from "../../lib/countries.ts";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";
import { cautionText, countryName, taxText } from "../../lib/taxes.ts";

/**
 * What a customer's bills will say, and what that means for the tax (ADR-0046, decision 14):
 * for the customer's owners, and for the staff.
 */
export function BuyerCard({
  customerId,
  title,
  canManage,
  staff,
}: {
  customerId: string;
  title: string;
  /** They can change it. */
  canManage: boolean;
  /** Set for the staff, who read what they should look into, and may accept a number. */
  staff?: { canAccept: boolean };
}) {
  const { data, error, isPending } = useQuery(
    BuyerService.method.readBuyer,
    { customerId },
    {
      // The tax office mostly answers within seconds.
      refetchInterval: (query) =>
        query.state.data?.buyer?.numberState === NumberState.ASKING ? 5000 : false,
    },
  );
  const queries = useQueryClient();
  const [changing, setChanging] = useState(false);
  const buyer = data?.buyer;
  const changed = () => queries.invalidateQueries();
  const caution = staff && data?.tax && cautionText(data.tax);
  const form = (
    <BuyerForm
      key={buyer?.updatedAt ? timestampMs(buyer.updatedAt) : 0}
      customerId={customerId}
      buyer={buyer}
      onDone={async () => {
        await changed();
        setChanging(false);
      }}
      onCancel={() => setChanging(false)}
    />
  );
  return (
    <Card
      title={title}
      description={staff && "What their bills will say. It decides on the tax, too."}
    >
      <div className="flex flex-col gap-4">
        {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
        {isPending && <p className="text-fg-muted">Loading…</p>}
        {data && !buyer && !(staff && changing) && (
          <p className="text-fg-muted">
            {staff
              ? "Nobody entered them yet."
              : "Please enter them, so that your bills are right."}
          </p>
        )}
        {buyer && !(staff && changing) && (
          <>
            <Details buyer={buyer} />
            <TaxNumber
              customerId={customerId}
              buyer={buyer}
              canManage={canManage}
              canAccept={staff?.canAccept ?? false}
              onChange={changed}
            />
          </>
        )}
        {staff && data?.tax && !changing && (
          <div className="flex flex-col gap-2 text-sm">
            <p>Hosting: {taxText(data.tax)}</p>
            {caution && <Notice tone="warning">{caution}</Notice>}
          </div>
        )}
        {data && canManage && !(staff && changing) && (
          <div>
            <Button onClick={() => setChanging(true)}>
              {buyer ? "Change…" : "Enter billing details…"}
            </Button>
          </div>
        )}
        {changing && staff && form}
        {!staff && (
          <Aside open={changing} title={title} onClose={() => setChanging(false)}>
            {form}
          </Aside>
        )}
      </div>
    </Card>
  );
}

function Details({ buyer: b }: { buyer: Buyer }) {
  const a = b.address;
  return (
    <div className="text-sm">
      <p className="font-medium">{b.name}</p>
      {a?.lines.map((l) => (
        <p key={l}>{l}</p>
      ))}
      <p>{[a?.postcode, a?.city, a?.region].filter(Boolean).join(" ")}</p>
      <p>{a && countryName(a.country)}</p>
      {b.email && <p className="mt-1">Bills go to {b.email}.</p>}
      {b.copies.length > 0 && (
        <p className="mt-1 break-words">Copies of them go to {b.copies.join(", ")}.</p>
      )}
      {b.language && <p className="mt-1">They are in {languageName(b.language)}.</p>}
    </div>
  );
}

/** A firm's tax number, what is known of it, and what can be done about it. */
function TaxNumber({
  customerId,
  buyer: b,
  canManage,
  canAccept,
  onChange,
}: {
  customerId: string;
  buyer: Buyer;
  canManage: boolean;
  canAccept: boolean;
  onChange: () => Promise<unknown>;
}) {
  const client = createClient(BuyerService, useTransport());
  const [accepting, setAccepting] = useState(false);
  const [why, setWhy] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  if (!b.taxNumber) {
    return b.firm ? <p className="text-sm text-fg-muted">No tax number.</p> : null;
  }

  async function run(what: () => Promise<unknown>) {
    setBusy(true);
    setError(undefined);
    try {
      await what();
      await onChange();
      setAccepting(false);
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }
  const good = b.numberState === NumberState.GOOD || b.numberState === NumberState.ACCEPTED;
  const checked = ![NumberState.UNASKED, NumberState.UNSPECIFIED].includes(b.numberState);
  return (
    <div className="flex flex-col gap-3 text-sm">
      <p className="flex flex-wrap items-center gap-x-2 gap-y-1">
        <span>Tax number {b.taxNumber}</span>
        {b.numberState === NumberState.GOOD && <Badge tone="success">Good</Badge>}
        {b.numberState === NumberState.ACCEPTED && <Badge tone="success">Accepted</Badge>}
        {b.numberState === NumberState.BAD && <Badge tone="danger">Not valid</Badge>}
        {b.numberState === NumberState.ASKING && <Badge tone="info">Being checked</Badge>}
      </p>
      {b.numberState === NumberState.GOOD && (
        <p className="text-fg-muted">
          The tax office confirmed it on {formatTime(b.numberAt)}
          {b.numberName && `, for ${b.numberName}`}
          {b.numberAddress && `, ${b.numberAddress.replaceAll("\n", ", ")}`}
          {b.numberProof && ` (question ${b.numberProof})`}.
        </p>
      )}
      {b.numberState === NumberState.ACCEPTED && (
        <p className="text-fg-muted">
          Accepted by hand on {formatTime(b.numberAt)}
          {b.acceptedBy && ` by ${b.acceptedBy}`}
          {b.acceptedWhy && `: ${b.acceptedWhy}`}
        </p>
      )}
      {canAccept && !good && b.address?.country === "US" && (
        <p className="text-fg-muted">
          A firm in the USA that sells your hosting on, or is let off, pays no sales tax if it sends
          you a certificate. Then accept its number by hand.
        </p>
      )}
      {b.numberState === NumberState.ASKING && (
        <p className="text-fg-muted">
          The tax office of that country has not answered yet. It is asked again by itself. Until
          then, the bills have tax on them.
        </p>
      )}
      {b.numberState === NumberState.BAD && (
        <Notice tone="warning">
          The tax office says that this number is not valid. As long as it is so, the bills have tax
          on them, as those of consumers do. Some firms have to ask their tax office to have it
          registered for business in other countries.
        </Notice>
      )}
      {error && <Notice tone="danger">{error}</Notice>}
      {!accepting && ((canManage && checked) || (canAccept && !good)) && (
        <div className="flex flex-wrap gap-2">
          {canManage && checked && (
            <Button
              busy={busy}
              onClick={() => void run(() => client.checkTaxNumber({ customerId }))}
            >
              Check it again
            </Button>
          )}
          {canAccept && !good && (
            <Button onClick={() => setAccepting(true)} disabled={busy}>
              Accept it by hand…
            </Button>
          )}
        </div>
      )}
      {accepting && (
        <form
          aria-label="Accept the tax number"
          noValidate
          className="flex flex-col gap-3 rounded-md border border-line p-3"
          onSubmit={(e) => {
            e.preventDefault();
            void run(() => client.acceptTaxNumber({ customerId, why }));
          }}
        >
          <Field
            label="Why it is good"
            hint="For whoever asks later, such as: they sent the letter of their tax office. If it was not good, the tax is yours to pay."
            maxLength={300}
            value={why}
            onChange={(e) => setWhy(e.target.value)}
          />
          <div className="flex flex-wrap gap-2">
            <Button type="submit" variant="primary" busy={busy}>
              Accept it
            </Button>
            <Button onClick={() => setAccepting(false)} disabled={busy}>
              Cancel
            </Button>
          </div>
        </form>
      )}
    </div>
  );
}

function BuyerForm({
  customerId,
  buyer,
  onDone,
  onCancel,
}: {
  customerId: string;
  buyer?: Buyer;
  onDone: () => Promise<unknown>;
  onCancel: () => void;
}) {
  const transport = useTransport();
  const [draft, setDraft] = useState(() =>
    create(BuyerSchema, {
      ...(buyer ?? create(BuyerSchema)),
      address: buyer?.address ?? create(PostalAddressSchema),
    }),
  );
  // As one text: a line that is being written is a line.
  const [lines, setLines] = useState((buyer?.address?.lines ?? []).join("\n"));
  const [copies, setCopies] = useState((buyer?.copies ?? []).join(", "));
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const address = draft.address ?? create(PostalAddressSchema);
  const set = (change: Partial<Buyer>) => setDraft((d) => create(BuyerSchema, { ...d, ...change }));

  async function save(event: FormEvent) {
    event.preventDefault();
    setBusy(true);
    setError(undefined);
    try {
      await createClient(BuyerService, transport).saveBuyer({
        customerId,
        buyer: {
          firm: draft.firm,
          name: draft.name,
          email: draft.email,
          copies: copies.split(/[\s,;]+/).filter(Boolean),
          language: draft.language,
          taxNumber: draft.firm ? draft.taxNumber : "",
          address: { ...address, lines: lines.split("\n") },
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
      aria-label="Billing details"
      className="@container flex flex-col gap-4"
    >
      <ChoiceGroup
        legend="Who buys"
        name="buyer-kind"
        layout="grid"
        choices={[
          { value: "person", label: "A person", hint: "For yourself, or a club without a firm." },
          { value: "firm", label: "A firm", hint: "For a business, also if it is only you." },
        ]}
        value={draft.firm ? "firm" : "person"}
        onChange={(v) => set({ firm: v === "firm" })}
      />
      <Field
        label={draft.firm ? "Legal name of the firm" : "Name"}
        required
        autoComplete={draft.firm ? "organization" : "name"}
        maxLength={200}
        value={draft.name}
        onChange={(e) => set({ name: e.target.value })}
      />
      <TextArea
        label="Street and number"
        hint="Up to 3 lines."
        rows={2}
        required
        autoComplete="street-address"
        value={lines}
        onChange={(e) => setLines(e.target.value)}
      />
      <div className="grid grid-cols-1 items-start gap-3 @sm:grid-cols-2 @3xl:grid-cols-4">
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
      <div className="grid grid-cols-1 items-start gap-3 @sm:grid-cols-2">
        <Field
          label="Email address for bills"
          hint="Empty for the owners of this account."
          type="email"
          value={draft.email}
          onChange={(e) => set({ email: e.target.value })}
        />
        <Field
          label="Copies of bills go to"
          hint="Such as a bookkeeper. Up to 5 email addresses, with commas between them."
          value={copies}
          onChange={(e) => setCopies(e.target.value)}
        />
        <SelectField
          label="Language of bills"
          value={draft.language}
          onChange={(e) => set({ language: e.target.value })}
        >
          <option value="">The usual one of your host</option>
          {paperLanguages.map((l) => (
            <option key={l.code} value={l.code}>
              {l.name}
            </option>
          ))}
        </SelectField>
        {draft.firm && (
          <Field
            label="Tax number"
            hint="The VAT number, such as FR12345678901. In the EU, it is checked with the tax office. May be empty."
            autoComplete="off"
            value={draft.taxNumber}
            onChange={(e) => set({ taxNumber: e.target.value })}
          />
        )}
      </div>
      {error && <Notice tone="danger">{error}</Notice>}
      <div className="flex flex-wrap gap-2">
        <Button type="submit" variant="primary" busy={busy}>
          Save billing details
        </Button>
        <Button onClick={onCancel} disabled={busy}>
          Cancel
        </Button>
      </div>
    </form>
  );
}
