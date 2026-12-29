// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { type Customer, type GivenCustomer, ResellerService } from "@innkeeper/api";
import { Button, Checkbox, Notice, SelectField } from "@innkeeper/ui";
import { type FormEvent, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { StepUpCancelled } from "../../lib/stepup.ts";
import { Passkeys } from "../brands/Brands.tsx";
import { useStepUp } from "../StepUp.tsx";

/** How many go in one request. */
const atOnce = 200;

/** What a change of who looks after customers means for them. */
export function GivingMeans({
  fromReseller = "",
  ends = false,
  onEnds,
}: {
  /** Who looks after them now, if that is a reseller. */
  fromReseller?: string;
  /** What they have from that one ends. */
  ends?: boolean;
  onEnds?: (ends: boolean) => void;
}) {
  return (
    <div className="flex flex-col gap-3">
      <p className="text-sm text-fg-muted">
        Their projects run on, and keep what their plans say as limits of their own. Places for new
        projects go.{" "}
        {fromReseller === ""
          ? "Whoever has products, orders or open bills with you stays with you."
          : onEnds &&
            "Whoever has something from their reseller stays with them, unless you end it."}
      </p>
      {onEnds && (
        <Checkbox
          label={`End what they have from ${fromReseller}`}
          hint="Only if they are not looked after any more. What was sold to them here, or in a program of the reseller such as WHMCS, ends here today, and their websites go on without it. Innkeeper writes no bill and gives nothing back: what is still to be paid, or was paid for later, is between them and their reseller. They get an email that you look after them now."
          checked={ends}
          onChange={(e) => onEnds(e.target.checked)}
        />
      )}
    </div>
  );
}

/** Gives customers to somebody, and keeps what came of each. */
export function useGive(onDone: () => Promise<unknown>) {
  const transport = useTransport();
  const stepUp = useStepUp();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const [given, setGiven] = useState<GivenCustomer[]>([]);
  async function give(ids: string[], resellerId: string, endContracts = false) {
    setBusy(true);
    setError(undefined);
    setGiven([]);
    const all: GivenCustomer[] = [];
    try {
      const client = createClient(ResellerService, transport);
      for (let i = 0; i < ids.length; i += atOnce) {
        const customerIds = ids.slice(i, i + atOnce);
        const res = await stepUp(() =>
          client.giveCustomers({ customerIds, resellerId, endContracts }),
        );
        all.push(...res.customers);
      }
    } catch (e) {
      if (!(e instanceof StepUpCancelled)) setError(errorMessage(e));
    } finally {
      setGiven(all);
      await onDone();
      setBusy(false);
    }
    return all;
  }
  return { give, busy, error, given };
}

/** What came of each customer who was to go to somebody else. */
export function Given({ given }: { given: GivenCustomer[] }) {
  const stayed = given.filter((g) => g.problem !== "");
  const went = given.length - stayed.length;
  if (given.length === 0) return null;
  return (
    <div className="flex flex-col gap-3">
      {went > 0 && (
        <Notice tone="success">
          {went === 1 ? "1 customer has" : `${went} customers have`} somebody else to look after
          them now.
        </Notice>
      )}
      {stayed.length > 0 && (
        <Notice
          tone="warning"
          title={stayed.length === 1 ? "One stayed" : `${stayed.length} stayed`}
        >
          <ul className="list-disc ps-5">
            {stayed.map((g) => (
              <li key={g.id} className="break-words">
                {g.name || "Somebody"}: {g.problem}
              </li>
            ))}
          </ul>
        </Notice>
      )}
      {given.map(
        (g) =>
          g.newPasskeys && (
            <div key={g.id} className="flex flex-col gap-1">
              <p className="text-sm font-medium break-words">{g.name}</p>
              <Passkeys of={g.newPasskeys} />
            </div>
          ),
      )}
    </div>
  );
}

/** Gives the customers who are chosen among those shown to a reseller, or takes them back (ADR-0068). */
export function GiveCustomers({
  shown,
  chosen,
  onChoose,
  resellers,
  onDone,
}: {
  shown: Customer[];
  chosen: ReadonlySet<string>;
  onChoose: (ids: ReadonlySet<string>) => void;
  resellers: Customer[];
  onDone: () => Promise<unknown>;
}) {
  const [asking, setAsking] = useState(false);
  const [to, setTo] = useState("");
  const [ends, setEnds] = useState(false);
  const { give, busy, error, given } = useGive(onDone);
  // One that a search hides does not go unseen.
  const customers = shown.filter((c) => chosen.has(c.id));
  const from = new Set(customers.map((c) => c.resellerId).filter((id) => id !== ""));
  const oneOf = from.size === 1 ? resellers.find((r) => from.has(r.id))?.name : undefined;

  async function submit(event: FormEvent) {
    event.preventDefault();
    const res = await give(
      customers.map((c) => c.id),
      to === "host" ? "" : to,
      ends && from.size > 0,
    );
    if (res.length === 0) return;
    setAsking(false);
    setEnds(false);
    onChoose(new Set());
  }

  return (
    <fieldset className="flex flex-col gap-3 rounded-md border border-line p-3">
      <legend className="sr-only">Several customers at once</legend>
      <div className="flex flex-wrap items-center gap-3">
        <Checkbox
          label={customers.length > 0 ? `${customers.length} chosen` : "Choose all"}
          aria-label="Choose all that are shown"
          checked={customers.length === shown.length}
          onChange={(e) => {
            setAsking(false);
            onChoose(new Set(e.target.checked ? shown.map((c) => c.id) : []));
          }}
        />
        {customers.length > 0 && !asking && (
          <Button onClick={() => setAsking(true)}>Give to somebody…</Button>
        )}
      </div>
      {asking && customers.length > 0 && (
        <form
          aria-label="Give customers to somebody"
          onSubmit={submit}
          className="flex flex-col gap-3"
        >
          <SelectField
            label="Who looks after them from now on"
            value={to}
            onChange={(e) => setTo(e.target.value)}
          >
            <option value="">Choose one</option>
            <option value="host">You</option>
            {resellers.map((r) => (
              <option key={r.id} value={r.id}>
                {r.name}
              </option>
            ))}
          </SelectField>
          <GivingMeans
            fromReseller={from.size === 0 ? "" : (oneOf ?? "their resellers")}
            ends={ends}
            onEnds={from.size === 0 ? undefined : setEnds}
          />
          <div className="flex flex-wrap gap-2">
            <Button type="submit" variant="primary" busy={busy} disabled={to === ""}>
              {customers.length === 1 ? "Give 1 customer" : `Give ${customers.length} customers`}
            </Button>
            <Button onClick={() => setAsking(false)} disabled={busy}>
              Cancel
            </Button>
          </div>
        </form>
      )}
      {error && <Notice tone="danger">{error}</Notice>}
      <Given given={given} />
    </fieldset>
  );
}
