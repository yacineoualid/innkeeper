// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  ChangeService,
  type Choice,
  ProductKind,
  type Subscription,
  type Way,
  WayService,
} from "@innkeeper/api";
import { Button, Checkbox, ChoiceGroup, Notice } from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { type FormEvent, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatDate } from "../../lib/format.ts";
import { moneyText } from "../../lib/money.ts";
import { periods } from "../../lib/sales.ts";
import { plusTax } from "../../lib/taxes.ts";
import { wayName } from "../../lib/ways.ts";
import { goesOn, nameOf } from "./EndIt.tsx";

/** Whether there can be something to choose in its place. An ending has one price, so not for a domain. */
export const canChange = (s: Subscription) =>
  goesOn(s) && !s.endsOn && s.kind !== ProductKind.DOMAIN;

/** What a customer pays for a choice, with whatever tax is in it. */
export const pays = (c: Choice) =>
  c.pays &&
  `${moneyText(c.pays)} ${periods.find((p) => p.value === c.price?.period)?.after ?? ""}${plusTax(c.plusTax)}`;

/** What follows if somebody takes a choice, in sentences. */
export function Follows({
  choice: c,
  atOnce,
  staff,
  reseller,
  way,
}: {
  choice: Choice;
  atOnce: boolean;
  staff: boolean;
  /** It is about being a reseller, and not about a project. */
  reseller: boolean;
  /** With what the bill is paid at once. */
  way?: Way;
}) {
  const [have, their] = staff ? ["They have", "the project"] : ["You have", "your project"];
  const there = reseller ? `${have} as a reseller:` : `In ${their} there are`;
  if (c.tooMuch.length > 0 && !atOnce) {
    return (
      <Notice tone="warning" title="It does not fit">
        {there} {c.tooMuch.join("; ")}. Make room first.
      </Notice>
    );
  }
  if (!c.atOnce && !atOnce) {
    return (
      <p>
        {have} it from <strong>{c.from && formatDate(c.from)}</strong>. Until then nothing changes,
        and it can be taken back.
      </p>
    );
  }
  return (
    <>
      <p>
        {have} it from <strong>today</strong>.
      </p>
      {c.bill && (
        <p>
          The bill is {moneyText(c.bill)}
          {plusTax(c.plusTax)}
          {c.comesBack && `, and a credit note takes back ${moneyText(c.comesBack)} of the old one`}
          .{way && ` What is left to pay is taken from your ${wayName(way)} at once.`}
        </p>
      )}
      {c.tooMuch.length > 0 && (
        <Notice tone="warning">
          {there} {c.tooMuch.join("; ")}. Nothing of it is taken away, but nothing can be added.
        </Notice>
      )}
    </>
  );
}

/** Chooses what comes in the place of something (ADR-0048, decisions 17 to 20). */
export function ChangeForm({
  customerId,
  subscription: s,
  staff = false,
  onDone,
  onCancel,
}: {
  customerId: string;
  subscription: Subscription;
  staff?: boolean;
  onDone: () => Promise<unknown>;
  onCancel: () => void;
}) {
  const client = createClient(ChangeService, useTransport());
  const which = { customerId, subscriptionId: s.id };
  const { data, error: failed, isPending } = useQuery(ChangeService.method.listChoices, which);
  const pay = useQuery(WayService.method.readWay, { customerId }, { enabled: !staff });
  const [priceId, setPriceId] = useState("");
  const [atOnce, setAtOnce] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const choices = data?.choices ?? [];
  const chosen = choices.find((c) => c.price?.id === priceId);
  const fits = !chosen || chosen.tooMuch.length === 0 || atOnce;
  async function change(event: FormEvent) {
    event.preventDefault();
    if (!chosen) return setError("Choose one.");
    setBusy(true);
    setError(undefined);
    try {
      await client.changeSubscription({ ...which, priceId, atOnce: staff && atOnce });
      await onDone();
    } catch (e) {
      setError(errorMessage(e));
      setBusy(false);
    }
  }
  const problem = error ?? (failed && errorMessage(failed));
  return (
    <form
      onSubmit={change}
      noValidate
      aria-label={`Change ${nameOf(s)}`}
      className="flex w-full flex-col gap-4 rounded-md border border-line p-3 text-sm"
    >
      {isPending && <p className="text-fg-muted">Loading…</p>}
      {data && choices.length === 0 && <p>There is nothing else to choose.</p>}
      {choices.length > 0 && (
        <ChoiceGroup
          legend={`What comes in the place of ${s.productName}?`}
          name={`change-${s.id}`}
          value={priceId}
          onChange={(id) => {
            setPriceId(id);
            setError(undefined);
          }}
          choices={choices.map((c) => ({
            value: c.price?.id ?? "",
            label: c.productName,
            hint: c.productDescription || undefined,
            aside: pays(c),
          }))}
        />
      )}
      {chosen && staff && (!chosen.atOnce || chosen.tooMuch.length > 0) && (
        <Checkbox
          label="At once"
          hint={`Also if it costs less, and whatever ${s.kind === ProductKind.RESELLING ? "they have" : "the project has"}. What is left of the old one comes back.`}
          checked={atOnce}
          onChange={(e) => setAtOnce(e.target.checked)}
        />
      )}
      {chosen && (
        <Follows
          choice={chosen}
          atOnce={staff && atOnce}
          staff={staff}
          reseller={s.kind === ProductKind.RESELLING}
          way={pay.data?.way}
        />
      )}
      {s.agreed && chosen && (
        <p>
          The agreed price of {moneyText(s.agreed)} is for {s.productName} only.
        </p>
      )}
      {problem && <Notice tone="danger">{problem}</Notice>}
      <div className="flex flex-wrap gap-2">
        {choices.length > 0 && (
          <Button type="submit" variant="primary" busy={busy} disabled={!fits}>
            {chosen ? `Change to ${chosen.productName}` : "Change it"}
          </Button>
        )}
        <Button onClick={onCancel} disabled={busy}>
          Cancel
        </Button>
      </div>
    </form>
  );
}

/** The button for it, for a customer's owners. */
export function ChangeIt({
  customerId,
  subscription: s,
}: {
  customerId: string;
  subscription: Subscription;
}) {
  const queries = useQueryClient();
  const [open, setOpen] = useState(false);
  if (!canChange(s)) return null;
  if (!open) {
    return (
      <div>
        <Button onClick={() => setOpen(true)} aria-label={`Change… ${nameOf(s)}`}>
          Change…
        </Button>
      </div>
    );
  }
  return (
    <ChangeForm
      customerId={customerId}
      subscription={s}
      onDone={async () => {
        await queries.invalidateQueries();
        setOpen(false);
      }}
      onCancel={() => setOpen(false)}
    />
  );
}
