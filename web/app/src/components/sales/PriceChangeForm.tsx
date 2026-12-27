// SPDX-License-Identifier: AGPL-3.0-only

import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { type Price, PriceChangeService, type StartPriceChangeResponse } from "@innkeeper/api";
import { Button, ChoiceGroup, Field, Notice } from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { type FormEvent, useState } from "react";
import { dayOf, dayText } from "../../lib/billing.ts";
import { errorMessage } from "../../lib/errors.ts";
import { priceText } from "../../lib/sales.ts";

const count = (n: number, one: string, some: string) => (n === 1 ? `1 ${one}` : `${n} ${some}`);

/** Whom it is about, in a sentence. */
export function whoHears(r: Pick<StartPriceChangeResponse, "asked" | "told" | "leftOut">): string {
  const parts = [];
  if (r.asked > 0) parts.push(count(r.asked, "is asked", "are asked"));
  if (r.told > 0) parts.push(count(r.told, "is told", "are told"));
  if (r.leftOut > 0) {
    parts.push(
      `${count(r.leftOut, "is left out", "are left out")}, with a price of their own or without a day until which it is paid`,
    );
  }
  return `${parts.join(", ")}.`;
}

/** Changes a price for those who have a product at an earlier one (ADR-0048, decision 21). */
export function PriceChangeForm({
  from,
  to,
  onDone,
  onCancel,
}: {
  from: Price;
  to: Price;
  onDone: () => void;
  onCancel: () => void;
}) {
  const client = createClient(PriceChangeService, useTransport());
  const queries = useQueryClient();
  const [day, setDay] = useState(() => dayText(new Date(Date.now() + 45 * 86_400_000)));
  const [how, setHow] = useState<"ask" | "tell">("ask");
  const [seen, setSeen] = useState<StartPriceChangeResponse>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  async function start(event: FormEvent) {
    event.preventDefault();
    const on = dayOf(day);
    if (!on) return setError("Choose a day.");
    setBusy(true);
    setError(undefined);
    try {
      const request = {
        fromPriceId: from.id,
        toPriceId: to.id,
        startsOn: timestampFromDate(on),
        ask: how === "ask",
      };
      const res = await client.startPriceChange({ ...request, preview: !seen });
      if (!seen) {
        setSeen(res);
      } else {
        await queries.invalidateQueries();
        onDone();
      }
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }
  const change = () => {
    setSeen(undefined);
    setError(undefined);
  };
  return (
    <form
      onSubmit={start}
      noValidate
      aria-label={`Change ${priceText(from)} for those who have it`}
      className="flex flex-col gap-4 rounded-md border border-line p-3 text-sm"
    >
      <p>
        From {priceText(from)} to <strong>{priceText(to)}</strong>
      </p>
      <Field
        label="For periods that begin on this day or later"
        hint="A higher price needs 30 days. Nobody pays it in the middle of a period."
        type="date"
        className="sm:max-w-60"
        value={day}
        onChange={(e) => {
          setDay(e.target.value);
          change();
        }}
      />
      <ChoiceGroup
        legend="If it is higher"
        name={`how-${from.id}`}
        value={how}
        onChange={(h) => {
          setHow(h);
          change();
        }}
        choices={[
          {
            value: "ask",
            label: "Ask them",
            hint: "They pay the old price until they agree. This is safe everywhere.",
          },
          {
            value: "tell",
            label: "Tell them",
            hint: "They pay it unless they leave before. Consumers of a seller in Germany or Austria are asked all the same. For other countries, ask your lawyer.",
          },
        ]}
      />
      {seen && <Notice tone="info">{whoHears(seen)} Nobody was written to yet.</Notice>}
      {error && <Notice tone="danger">{error}</Notice>}
      <div className="flex flex-wrap gap-2">
        <Button type="submit" variant="primary" busy={busy}>
          {seen ? "Write to them" : "See whom it is about"}
        </Button>
        <Button onClick={onCancel} disabled={busy}>
          Cancel
        </Button>
      </div>
    </form>
  );
}
