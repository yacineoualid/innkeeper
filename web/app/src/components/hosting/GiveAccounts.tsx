// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { type Account, CustomerService } from "@innkeeper/api";
import { Button, Notice, SelectField } from "@innkeeper/ui";
import { type FormEvent, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { describeNames } from "../../lib/hosting.ts";
import { named } from "../../lib/resellers.ts";
import { useSide } from "../../lib/side.tsx";
import { useStepUp } from "../StepUp.tsx";
import { useOneByOne } from "./Suspend.tsx";

/** Gives several projects to a customer (ADR-0068, decision 21). */
export function GiveAccounts({ accounts, onDone }: { accounts: Account[]; onDone: () => void }) {
  const transport = useTransport();
  const stepUp = useStepUp();
  const { resellerId, staff } = useSide();
  const { data, error } = useQuery(CustomerService.method.listCustomers, { resellerId });
  const [to, setTo] = useState("");
  const { busy, run, errors } = useOneByOne(onDone);
  const names = describeNames(accounts);

  function submit(event: FormEvent) {
    event.preventDefault();
    const customers = createClient(CustomerService, transport);
    const customerId = to === "host" ? "" : to;
    void run(accounts, (a) => stepUp(() => customers.moveProject({ projectId: a.id, customerId })));
  }

  return (
    <form
      aria-label={`Give ${names} to a customer`}
      noValidate
      onSubmit={submit}
      className="flex flex-col gap-3 rounded-md border border-line p-3"
    >
      <SelectField label="To" value={to} onChange={(e) => setTo(e.target.value)}>
        <option value="">Choose one</option>
        {staff && <option value="host">Nobody: your own projects</option>}
        {named(data?.customers ?? []).map((c) => (
          <option key={c.id} value={c.id}>
            {c.name}
          </option>
        ))}
      </SelectField>
      <p className="text-sm text-fg-muted">
        Whoever could touch a project before cannot any longer, its guests included. SSH keys stay.
      </p>
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {errors}
      <div className="flex flex-wrap gap-2">
        <Button type="submit" variant="primary" busy={busy} disabled={to === ""}>
          Give them {names}
        </Button>
        <Button onClick={onDone} disabled={busy}>
          Cancel
        </Button>
      </div>
    </form>
  );
}
