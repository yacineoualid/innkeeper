// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { type CreateCustomerResponse, type Customer, CustomerService } from "@innkeeper/api";
import { Button, Card, EmptyState, Field, Notice, SelectField } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { Plus, Users } from "lucide-react";
import { type FormEvent, useState } from "react";
import { useAsked } from "../../lib/asked.ts";
import { errorMessage } from "../../lib/errors.ts";
import { formatDate } from "../../lib/format.ts";
import { useSide } from "../../lib/side.tsx";
import { StepUpCancelled } from "../../lib/stepup.ts";
import { useBrands } from "../brands/CustomerBrand.tsx";
import { Invited } from "../people/People.tsx";
import { GiveCustomers } from "../resellers/GiveCustomers.tsx";
import { useStepUp } from "../StepUp.tsx";

/** Whose customers are shown, as the staff see all. */
type Whose = "all" | "yours" | "resellers" | `of ${string}`;

/** The customers whom somebody looks after, and for managers a form to add one (ADR-0034, ADR-0068). */
export function CustomerList({ canManage }: { canManage: boolean }) {
  const side = useSide();
  const { data, error, isPending, refetch } = useQuery(CustomerService.method.listCustomers, {
    resellerId: side.resellerId,
  });
  const [search, setSearch] = useState("");
  const [whose, setWhose] = useState<Whose>("all");
  const [chosen, setChosen] = useState<ReadonlySet<string>>(new Set());
  const all = data?.customers ?? [];
  const resellers = all.filter((c) => c.reseller);
  const nameOf = (id: string) => resellers.find((r) => r.id === id)?.name ?? "";
  const words = search.trim().toLowerCase();
  const shown = all.filter(
    (c) =>
      (words === "" || [c.name, ...c.owners].some((t) => t.toLowerCase().includes(words))) &&
      (whose === "all" ||
        (whose === "yours" && c.resellerId === "") ||
        (whose === "resellers" && c.reseller) ||
        whose === `of ${c.resellerId}`),
  );
  // The staff can give them to somebody, once there is a reseller.
  const gives = side.staff && canManage && resellers.length > 0;
  return (
    <>
      <Card title="Customers">
        <div className="flex flex-col gap-4">
          {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
          {isPending && <p className="text-fg-muted">Loading…</p>}
          {data && all.length === 0 && (
            <EmptyState icon={<Users size={28} />} title="No customers yet">
              A customer has projects of its own, and people who sign in and see these and no
              others.
            </EmptyState>
          )}
          {all.length > 1 && (
            <div className="grid gap-3 sm:grid-cols-2">
              <Field
                label="Search"
                type="search"
                placeholder="Name or owner"
                autoComplete="off"
                value={search}
                onChange={(e) => setSearch(e.target.value)}
              />
              {resellers.length > 0 && (
                <SelectField
                  label="Show"
                  value={whose}
                  onChange={(e) => setWhose(e.target.value as Whose)}
                >
                  <option value="all">All</option>
                  <option value="yours">Those whom you look after</option>
                  <option value="resellers">Resellers</option>
                  {resellers.map((r) => (
                    <option key={r.id} value={`of ${r.id}`}>
                      Customers of {r.name}
                    </option>
                  ))}
                </SelectField>
              )}
            </div>
          )}
          {all.length > 0 && shown.length === 0 && (
            <p className="text-fg-muted">None of the customers is like that.</p>
          )}
          {gives && shown.length > 0 && (
            <GiveCustomers
              shown={shown}
              chosen={chosen}
              onChoose={setChosen}
              resellers={resellers}
              onDone={refetch}
            />
          )}
          {shown.length > 0 && (
            <ul aria-label="Customers" className="divide-y divide-line">
              {shown.map((c) => (
                <li key={c.id} className="flex items-start gap-3 py-3">
                  {gives && (
                    <input
                      type="checkbox"
                      aria-label={`Choose ${c.name}`}
                      checked={chosen.has(c.id)}
                      onChange={(e) =>
                        setChosen((now) => {
                          const next = new Set(now);
                          if (e.target.checked) next.add(c.id);
                          else next.delete(c.id);
                          return next;
                        })
                      }
                      className="mt-1 size-4 shrink-0 accent-primary focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-focus"
                    />
                  )}
                  <div className="min-w-0">
                    <Link
                      to="/console/customers/$customerId"
                      params={{ customerId: c.id }}
                      className="font-medium break-words underline-offset-4 hover:underline"
                    >
                      {c.name}
                    </Link>
                    <p className="text-xs text-fg-muted">
                      {side.staff && c.resellerId !== "" && `Of ${nameOf(c.resellerId)} · `}
                      {describe(c)}
                    </p>
                  </div>
                </li>
              ))}
            </ul>
          )}
        </div>
      </Card>
      {canManage && <NewCustomer onCreated={refetch} />}
    </>
  );
}

/** A customer in one line, such as "2 projects · 1 person · Owner: Anna". */
export function describe(c: Customer): string {
  const count = (n: number, one: string, many: string) => `${n} ${n === 1 ? one : many}`;
  return [
    ...(c.reseller ? [`Reseller with ${count(c.customers, "customer", "customers")}`] : []),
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
  const { resellerId, staff } = useSide();
  const [name, setName] = useState("");
  const [ownerEmail, setOwnerEmail] = useState("");
  // A reseller's customers know the host as the reseller does.
  const brands = useBrands(staff);
  const [brandId, setBrandId] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const [created, setCreated] = useState<CreateCustomerResponse>();
  useAsked("customer", ({ fill = "" }) => setName(fill));

  async function create(event: FormEvent) {
    event.preventDefault();
    setBusy(true);
    setError(undefined);
    setCreated(undefined);
    try {
      const customers = createClient(CustomerService, transport);
      setCreated(
        await stepUp(() => customers.createCustomer({ name, ownerEmail, brandId, resellerId })),
      );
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
          , which says what it may have.
          {staff && " This is new: for now, only add customers whom you trust."}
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
