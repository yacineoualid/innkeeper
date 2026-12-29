// SPDX-License-Identifier: AGPL-3.0-only

import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { EndingService, ProductKind, type Subscription } from "@innkeeper/api";
import { Button, Checkbox, ChoiceGroup, Field, Notice } from "@innkeeper/ui";
import { type FormEvent, useState } from "react";
import { dayOf } from "../../lib/billing.ts";
import { errorMessage } from "../../lib/errors.ts";
import { formatDate } from "../../lib/format.ts";
import { EndingSentences, goesOn, nameOf } from "./EndIt.tsx";

type When = "period" | "day" | "now";

/** Ends something that a customer has, on a day that the staff choose. */
export function StaffEndIt({
  customerId,
  subscription: s,
  onDone,
  onCancel,
}: {
  customerId: string;
  subscription: Subscription;
  onDone: () => Promise<unknown>;
  onCancel: () => void;
}) {
  const client = createClient(EndingService, useTransport());
  const periods = goesOn(s);
  const [when, setWhen] = useState<When>(periods ? "period" : "now");
  const [day, setDay] = useState("");
  const [keepProject, setKeepProject] = useState(false);
  const [keepMoney, setKeepMoney] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const usual = useQuery(
    EndingService.method.readEnding,
    { customerId, subscriptionId: s.id },
    { enabled: periods },
  );
  const inPlace = s.kind === ProductKind.HOSTING && s.projectName !== "";
  async function end(event: FormEvent) {
    event.preventDefault();
    const on = dayOf(day);
    if (when === "day" && !on) return setError("Enter the last day.");
    const which = { customerId, subscriptionId: s.id };
    setBusy(true);
    setError(undefined);
    try {
      if (when === "period") {
        await client.planEnding(which);
      } else {
        await client.endSubscription({
          ...which,
          endsOn: when === "day" && on ? timestampFromDate(on) : undefined,
          keepProject: inPlace && keepProject,
          keepMoney,
        });
      }
      await onDone();
    } catch (e) {
      setError(errorMessage(e));
      setBusy(false);
    }
  }
  return (
    <form
      onSubmit={end}
      noValidate
      aria-label={`End ${nameOf(s)}`}
      className="flex flex-col gap-4 rounded-md border border-line p-3 text-sm"
    >
      {periods && (
        <ChoiceGroup
          legend="When?"
          name={`when-${s.id}`}
          value={when}
          onChange={setWhen}
          choices={[
            {
              value: "period",
              label: "As if they ended it today",
              hint: usual.data?.endsOn ? `Until ${formatDate(usual.data.endsOn)}.` : undefined,
            },
            { value: "day", label: "On a day" },
            { value: "now", label: "Now" },
          ]}
        />
      )}
      {when === "period" && usual.data && <EndingSentences ending={usual.data} whose="theirs" />}
      {when === "period" && usual.error && (
        <Notice tone="danger">{errorMessage(usual.error)}</Notice>
      )}
      {when === "day" && (
        <Field
          label="Last day"
          type="date"
          className="sm:max-w-60"
          value={day}
          onChange={(e) => setDay(e.target.value)}
        />
      )}
      {when !== "period" && inPlace && (
        <Checkbox
          label={`Keep ${s.projectName} running`}
          hint="It stays as it is, with its plan, and belongs to no product any more. Without this, it is suspended."
          checked={keepProject}
          onChange={(e) => setKeepProject(e.target.checked)}
        />
      )}
      {when !== "period" && s.kind === ProductKind.EXTRA && s.projectName && !s.projectRemoved && (
        <p>
          What it gives {s.projectName} is gone then. Nothing that is there is taken away, but
          nothing can be added over the plan's limits.
        </p>
      )}
      {when !== "period" && s.kind === ProductKind.RESELLING && (
        <p>
          They are no reseller any more then. If they still have customers, what these have goes on,
          and the reseller can change nothing there. Then say who looks after them.
        </p>
      )}
      {when !== "period" && periods && (
        <Checkbox
          label="Do not pay back what was billed for the time after it"
          hint="Without this, it comes back by days, with a credit note."
          checked={keepMoney}
          onChange={(e) => setKeepMoney(e.target.checked)}
        />
      )}
      {error && <Notice tone="danger">{error}</Notice>}
      <div className="flex flex-wrap gap-2">
        <Button type="submit" variant="danger" busy={busy}>
          {when === "now" ? `End ${s.productName} now` : `End ${s.productName}`}
        </Button>
        <Button onClick={onCancel} disabled={busy}>
          Cancel
        </Button>
      </div>
    </form>
  );
}
