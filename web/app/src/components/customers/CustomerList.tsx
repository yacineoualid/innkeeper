// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { type CreateCustomerResponse, type Customer, CustomerService } from "@innkeeper/api";
import { Button, Card, EmptyState, Field, Notice, SelectField } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { Plus, Users } from "lucide-react";
import { type FormEvent, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatDate } from "../../lib/format.ts";
import { StepUpCancelled } from "../../lib/stepup.ts";
import { useBrands } from "../brands/CustomerBrand.tsx";
import { Invited } from "../people/People.tsx";
import { useStepUp } from "../StepUp.tsx";

/** The host's customers, and for managers a form to add one (ADR-0034). */
export function CustomerList({ canManage }: { canManage: boolean }) {
  const { data, error, isPending, refetch } = useQuery(CustomerService.method.listCustomers);
  return (
    <>
      <Card title="Customers">
        {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
        {isPending && <p className="text-fg-muted">Loading…</p>}
        {data &&
          (data.customers.length === 0 ? (
            <EmptyState icon={<Users size={28} />} title="No customers yet">
              A customer has projects of its own, and people who sign in and see these and no
              others.
            </EmptyState>
          ) : (
            <ul aria-label="Customers" className="divide-y divide-line">
              {data.customers.map((c) => (
                <li key={c.id} className="py-3">
                  <Link
                    to="/console/customers/$customerId"
                    params={{ customerId: c.id }}
                    className="font-medium break-words underline-offset-4 hover:underline"
                  >
                    {c.name}
                  </Link>
                  <p className="text-xs text-fg-muted">{describe(c)}</p>
                </li>
              ))}
            </ul>
          ))}
      </Card>
      {canManage && <NewCustomer onCreated={refetch} />}
    </>
  );
}

/** A customer in one line, such as "2 projects · 1 person · Owner: Anna". */
export function describe(c: Customer): string {
  const count = (n: number, one: string, many: string) => `${n} ${n === 1 ? one : many}`;
  return [
    count(c.projects, "project", "projects"),
    count(c.people, "person", "people"),
    c.owners.length > 0
      ? `${c.owners.length === 1 ? "Owner" : "Owners"}: ${c.owners.join(", ")}`
      : "No owner yet",
    ...(c.newUntil ? [`New until ${formatDate(c.newUntil)}`] : []),
  ].join(" · ");
}

function NewCustomer({ onCreated }: { onCreated: () => Promise<unknown> }) {
  const transport = useTransport();
  const stepUp = useStepUp();
  const [name, setName] = useState("");
  const [ownerEmail, setOwnerEmail] = useState("");
  const brands = useBrands();
  const [brandId, setBrandId] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const [created, setCreated] = useState<CreateCustomerResponse>();

  async function create(event: FormEvent) {
    event.preventDefault();
    setBusy(true);
    setError(undefined);
    setCreated(undefined);
    try {
      const customers = createClient(CustomerService, transport);
      setCreated(await stepUp(() => customers.createCustomer({ name, ownerEmail, brandId })));
      setName("");
      setOwnerEmail("");
      await onCreated();
    } catch (e) {
      if (!(e instanceof StepUpCancelled)) setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Card title="New customer">
      <div className="flex flex-col gap-4">
        <Notice tone="info">
          Give each project of a customer a{" "}
          <Link to="/console/plans" className="font-medium underline">
            plan
          </Link>
          , which says what it may have. This is new: for now, only add customers whom you trust.
        </Notice>
        <form onSubmit={create} className="flex flex-col gap-4">
          <Field
            label="Name"
            hint="Of a company, or of a person."
            required
            maxLength={100}
            autoComplete="off"
            value={name}
            onChange={(e) => setName(e.target.value)}
          />
          <Field
            label="Owner's email address"
            hint="They get an invitation, sign in with a passkey, and can invite others."
            type="email"
            required
            autoComplete="off"
            value={ownerEmail}
            onChange={(e) => setOwnerEmail(e.target.value)}
          />
          {brands && (
            <SelectField
              label="Brand"
              hint="How they know you, and where they sign in."
              value={brandId}
              onChange={(e) => setBrandId(e.target.value)}
            >
              {brands.map((b) => (
                <option key={b.id} value={b.first ? "" : b.id}>
                  {b.name || "Your own"}
                </option>
              ))}
            </SelectField>
          )}
          {error && <Notice tone="danger">{error}</Notice>}
          <div>
            <Button type="submit" variant="primary" busy={busy}>
              {!busy && <Plus aria-hidden size={16} />}
              Add customer
            </Button>
          </div>
        </form>
        {created?.invitation && <Invited email={created.invitation.email} url={created.url} />}
      </div>
    </Card>
  );
}
