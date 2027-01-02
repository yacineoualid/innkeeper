// SPDX-License-Identifier: AGPL-3.0-only

import type { Timestamp } from "@bufbuild/protobuf/wkt";
import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { type Account, type Customer, CustomerService, HostingService } from "@innkeeper/api";
import { Badge, Button, Card, Field, Notice, SelectField } from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate } from "@tanstack/react-router";
import { type FormEvent, useId, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { ForFirm } from "../../lib/firm.tsx";
import { formatDate } from "../../lib/format.ts";
import { checkName, describeLimits, describeState } from "../../lib/hosting.ts";
import { named } from "../../lib/resellers.ts";
import { Permission } from "../../lib/session.ts";
import { useSide } from "../../lib/side.tsx";
import { StepUpCancelled } from "../../lib/stepup.ts";
import { CustomerAccount } from "../billing/CustomerAccount.tsx";
import { CustomerWarnings } from "../billing/FraudWarnings.tsx";
import { CustomerBrand } from "../brands/CustomerBrand.tsx";
import { Looks } from "../people/Looks.tsx";
import { People } from "../people/People.tsx";
import { PlanChoice, usePlanChoice } from "../plans/PlanChoice.tsx";
import { Programs } from "../programs/Programs.tsx";
import { CustomerReseller } from "../resellers/CustomerReseller.tsx";
import { useStepUp } from "../StepUp.tsx";
import { CustomerBuyer } from "../sales/CustomerBuyer.tsx";
import { CustomerProducts } from "../sales/CustomerProducts.tsx";
import { CustomerTerms } from "../sales/CustomerTerms.tsx";
import { LookAs } from "./LookAs.tsx";
import { Places } from "./Places.tsx";

/** A customer: its people, its projects, its name, and its end. */
export function CustomerPage({
  id,
  canManage,
  canManagePeople,
  canManagePrograms,
  canManageProjects,
  canManageBrands,
  myId,
}: {
  id: string;
  canManage: boolean;
  canManagePeople: boolean;
  canManagePrograms: boolean;
  canManageProjects: boolean;
  canManageBrands: boolean;
  myId: string | undefined;
}) {
  const side = useSide();
  const { data, error, isPending, refetch } = useQuery(CustomerService.method.listCustomers, {
    resellerId: side.resellerId,
  });
  const projects = useQuery(HostingService.method.listAccounts, { resellerId: side.resellerId });
  const back = (
    <Link
      to="/console/customers"
      className="text-sm text-fg-muted underline-offset-4 hover:underline"
    >
      All customers
    </Link>
  );
  if (error) return <Notice tone="danger">{errorMessage(error)}</Notice>;
  if (isPending) return <p className="text-fg-muted">Loading…</p>;
  const customer = data.customers.find((c) => c.id === id);
  if (!customer) {
    return (
      <div className="flex flex-col gap-4">
        {back}
        <Notice tone="warning">This customer does not exist, or it was removed.</Notice>
      </div>
    );
  }
  const theirs = projects.data?.accounts.filter((a) => a.customerId === id) ?? [];
  // The host sells to its own customers, and not to those of a reseller. A reseller may do so here, too.
  const hosts = side.staff && customer.resellerId === "";
  const sells = hosts || (side.firmId !== "" && side.can(Permission.SalesRead));
  const firm = hosts ? customer.sellerId : side.firmId;
  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-col gap-2">
        {back}
        <h1 className="text-2xl font-semibold break-words">{customer.name}</h1>
      </div>
      {sells && (
        <ForFirm id={firm} resellerId={side.resellerId}>
          <CustomerWarnings customerId={id} />
        </ForFirm>
      )}
      {side.staff && customer.newUntil && (
        <Newcomer
          customer={customer}
          until={customer.newUntil}
          canManage={canManage}
          onChange={refetch}
        />
      )}
      <People
        place={{ customerId: id }}
        head={(action) => (
          <div className="flex flex-wrap items-center justify-between gap-x-6 gap-y-3">
            <h2 className="text-lg font-semibold">People</h2>
            {action}
          </div>
        )}
        projects={theirs}
        nobody="Nobody has accepted an invitation yet."
        canManage={canManagePeople}
        myId={myId}
      />
      {canManagePrograms && (
        <Programs
          customerId={id}
          title="Programs"
          intro={`Programs of ${customer.name}, with keys of their own. Its owners make them on their page Programs, and you can stop them.`}
        />
      )}
      {canManagePrograms && side.staff && customer.reseller && (
        <Programs
          resellerId={id}
          title="Programs for their customers"
          intro={`They do with the customers of ${customer.name} what its owners can. These make them on their page Programs, and you can stop them.`}
        />
      )}
      <Projects
        customer={customer}
        others={named(data.customers).filter((c) => c.id !== id)}
        mayBeHosts={side.staff}
        canMove={canManage}
        canCreate={canManageProjects}
        onChange={refetch}
      />
      {sells && (
        // What they can have is up to the firm from which they buy.
        <ForFirm id={firm} resellerId={side.resellerId}>
          <CustomerProducts customer={customer} />
          <CustomerAccount customer={customer} />
          <CustomerBuyer customer={customer} />
          <CustomerTerms customer={customer} />
        </ForFirm>
      )}
      <Places customer={customer} canManage={canManage} />
      {side.staff && (
        <CustomerReseller
          customer={customer}
          all={data.customers}
          canManage={canManage}
          onChange={refetch}
        />
      )}
      {hosts && (
        <CustomerBrand customer={customer} canManage={canManageBrands} onChange={refetch} />
      )}
      <LookAs customer={customer} />
      {canManagePeople && (
        <Looks
          customerId={id}
          title={side.staff ? "Who of the staff looked" : "Who looked"}
          intro={`The owners of ${customer.name} read the same on their page People.`}
        />
      )}
      {canManage && (
        <>
          <Rename customer={customer} onChange={refetch} />
          {side.staff && !customer.newUntil && (
            <LookCloser customer={customer} onChange={refetch} />
          )}
          <Remove customer={customer} />
        </>
      )}
    </div>
  );
}

/** Says whether the host knows a customer. */
function useKnown(customer: Customer, onChange: () => Promise<unknown>) {
  const transport = useTransport();
  const [busy, setBusy] = useState<"known" | "new">();
  const [error, setError] = useState<string>();
  const set = async (known: boolean) => {
    setBusy(known ? "known" : "new");
    setError(undefined);
    try {
      await createClient(CustomerService, transport).setCustomerKnown({ id: customer.id, known });
      await onChange();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(undefined);
    }
  };
  return { set, busy, error };
}

/** Somebody who came through the shop, for their first 30 days (ADR-0052). */
function Newcomer({
  customer,
  until,
  canManage,
  onChange,
}: {
  customer: Customer;
  until: Timestamp;
  canManage: boolean;
  onChange: () => Promise<unknown>;
}) {
  const { set, busy, error } = useKnown(customer, onChange);
  return (
    <Card
      title="New customer"
      description={`Until ${formatDate(until)}, or until you say that you know them.`}
    >
      <div className="flex flex-col gap-3">
        <p>
          Meanwhile, all mailboxes and programs of a project together can write to 100 recipients an
          hour, Innkeeper looks for harmful files every hour, and you hear of it if something keeps
          the processor busy. If you suspend a project of theirs, they stay new for 30 days more.
        </p>
        {canManage && (
          <div className="flex flex-wrap gap-2">
            <Button onClick={() => set(true)} busy={busy === "known"} disabled={busy !== undefined}>
              We know them
            </Button>
            <Button
              onClick={() => set(false)}
              busy={busy === "new"}
              disabled={busy !== undefined}
              variant="ghost"
            >
              30 days from today
            </Button>
          </div>
        )}
        {error && <Notice tone="danger">{error}</Notice>}
      </div>
    </Card>
  );
}

/** Treats a customer as new, with whom something was wrong. */
function LookCloser({
  customer,
  onChange,
}: {
  customer: Customer;
  onChange: () => Promise<unknown>;
}) {
  const { set, busy, error } = useKnown(customer, onChange);
  return (
    <Card title="Look closer">
      <div className="flex flex-col items-start gap-3">
        <p>
          You know {customer.name}. If you have doubts, treat them as new for 30 days: they send
          less mail, and Innkeeper looks at their files every hour.
        </p>
        <Button onClick={() => set(false)} busy={busy !== undefined}>
          Treat as new
        </Button>
        {error && <Notice tone="danger">{error}</Notice>}
      </div>
    </Card>
  );
}

function Projects({
  customer,
  others,
  mayBeHosts,
  canMove,
  canCreate,
  onChange,
}: {
  customer: Customer;
  others: Customer[];
  /** A project can go to the host itself. */
  mayBeHosts: boolean;
  canMove: boolean;
  canCreate: boolean;
  onChange: () => Promise<unknown>;
}) {
  const { resellerId } = useSide();
  const { data, error, isPending, refetch } = useQuery(HostingService.method.listAccounts, {
    resellerId,
  });
  const changed = () => Promise.all([refetch(), onChange()]);
  const theirs = data?.accounts.filter((a) => a.customerId === customer.id) ?? [];
  const elsewhere = data?.accounts.filter((a) => a.customerId !== customer.id) ?? [];
  return (
    <Card title="Projects">
      <div className="flex flex-col gap-5">
        {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
        {isPending && <p className="text-fg-muted">Loading…</p>}
        {data && theirs.length === 0 && <p className="text-fg-muted">No projects yet.</p>}
        {theirs.length > 0 && (
          <ul aria-label="Projects" className="divide-y divide-line rounded-md border border-line">
            {theirs.map((p) => (
              <ProjectItem
                key={p.id}
                project={p}
                others={others}
                mayBeHosts={mayBeHosts}
                canMove={canMove}
                onMoved={changed}
              />
            ))}
          </ul>
        )}
        {canCreate && <NewProject customer={customer} onCreated={changed} />}
        {canMove && elsewhere.length > 0 && (
          <BringHere customer={customer} projects={elsewhere} onMoved={changed} />
        )}
      </div>
    </Card>
  );
}

/** Moves a project, with what the page says of it. */
function useMove(onMoved: () => Promise<unknown>) {
  const transport = useTransport();
  const stepUp = useStepUp();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  async function move(projectId: string, customerId: string) {
    setBusy(true);
    setError(undefined);
    try {
      const customers = createClient(CustomerService, transport);
      await stepUp(() => customers.moveProject({ projectId, customerId }));
      await onMoved();
      return true;
    } catch (e) {
      if (!(e instanceof StepUpCancelled)) setError(errorMessage(e));
      return false;
    } finally {
      setBusy(false);
    }
  }
  return { move, busy, error };
}

function ProjectItem({
  project,
  others,
  mayBeHosts,
  canMove,
  onMoved,
}: {
  project: Account;
  others: Customer[];
  mayBeHosts: boolean;
  canMove: boolean;
  onMoved: () => Promise<unknown>;
}) {
  const [moving, setMoving] = useState(false);
  const [to, setTo] = useState("");
  const { move, busy, error } = useMove(onMoved);
  const { label, tone } = describeState(project.state);
  return (
    <li className="flex flex-col gap-3 p-3">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="min-w-0">
          <Link
            to="/panel/projects/$projectId/{-$section}/{-$item}/{-$part}"
            params={{ projectId: project.id }}
            className="font-medium underline-offset-4 hover:underline"
          >
            {project.name}
          </Link>
          <p className="text-xs text-fg-muted">
            {project.planName && `Plan ${project.planName}: `}
            {describeLimits(project.limits)}
          </p>
        </div>
        <div className="flex items-center gap-3">
          <Badge tone={tone}>{label}</Badge>
          {canMove && !moving && (mayBeHosts || others.length > 0) && (
            <Button onClick={() => setMoving(true)} aria-label={`Move ${project.name}`}>
              Move
            </Button>
          )}
        </div>
      </div>
      {moving && (
        <form
          aria-label={`Move ${project.name}`}
          className="flex flex-col gap-3"
          onSubmit={(e) => {
            e.preventDefault();
            void move(project.id, to);
          }}
        >
          <SelectField label="To" value={to} onChange={(e) => setTo(e.target.value)}>
            <option value="">{mayBeHosts ? "Your own projects" : "Choose one"}</option>
            {others.map((c) => (
              <option key={c.id} value={c.id}>
                {c.name}
              </option>
            ))}
          </SelectField>
          <MoveWarning />
          {error && <Notice tone="danger">{error}</Notice>}
          <div className="flex flex-wrap gap-2">
            <Button type="submit" variant="primary" busy={busy} disabled={!mayBeHosts && to === ""}>
              Move {project.name}
            </Button>
            <Button onClick={() => setMoving(false)} disabled={busy}>
              Cancel
            </Button>
          </div>
        </form>
      )}
    </li>
  );
}

function MoveWarning() {
  return (
    <p className="text-sm text-fg-muted">
      Whoever could touch the project before cannot any longer, its guests included. SSH keys stay:
      look at them under Files, Other ways in.
    </p>
  );
}

function BringHere({
  customer,
  projects,
  onMoved,
}: {
  customer: Customer;
  projects: Account[];
  onMoved: () => Promise<unknown>;
}) {
  const [picked, setPicked] = useState("");
  const { move, busy, error } = useMove(onMoved);
  return (
    <form
      aria-label="Give this customer a project that is there already"
      className="flex flex-col gap-3 border-t border-line pt-4"
      onSubmit={(e) => {
        e.preventDefault();
        void move(picked, customer.id).then((ok) => ok && setPicked(""));
      }}
    >
      <div className="grid gap-3 sm:grid-cols-[1fr_auto] sm:items-end">
        <SelectField
          label="A project that is there already"
          value={picked}
          onChange={(e) => setPicked(e.target.value)}
        >
          <option value="">Choose one</option>
          {projects.map((p) => (
            <option key={p.id} value={p.id}>
              {p.customerName ? `${p.name}, of ${p.customerName}` : p.name}
            </option>
          ))}
        </SelectField>
        <Button type="submit" busy={busy} disabled={picked === ""}>
          Give it to {customer.name}
        </Button>
      </div>
      {picked !== "" && <MoveWarning />}
      {error && <Notice tone="danger">{error}</Notice>}
    </form>
  );
}

function NewProject({
  customer,
  onCreated,
}: {
  customer: Customer;
  onCreated: () => Promise<unknown>;
}) {
  const transport = useTransport();
  const hint = useId();
  const side = useSide();
  const choice = usePlanChoice(undefined, customer.resellerId);
  const [name, setName] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();

  async function create(event: FormEvent) {
    event.preventDefault();
    const wanted = name.trim();
    const problem = checkName(wanted);
    if (problem) {
      setError(problem);
      return;
    }
    setBusy(true);
    setError(undefined);
    try {
      const hosting = createClient(HostingService, transport);
      await hosting.createAccount({
        name: wanted,
        customerId: customer.id,
        planId: choice.plan?.id,
      });
      setName("");
      await onCreated();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  // The staff can make one without a plan, and nobody else.
  if (!side.staff && choice.plans.length === 0) {
    return (
      <p className="border-t border-line pt-4 text-sm text-fg-muted">
        For a new project,{" "}
        <Link to="/console/plans" className="font-medium underline">
          make a plan
        </Link>{" "}
        first: it says what the project may have.
      </p>
    );
  }
  return (
    <form onSubmit={create} noValidate className="flex flex-col gap-3 border-t border-line pt-4">
      <div className="grid gap-3 sm:grid-cols-[1fr_auto] sm:items-end">
        <Field
          label="New project"
          aria-describedby={hint}
          value={name}
          onChange={(e) => setName(e.target.value)}
          autoComplete="off"
          autoCapitalize="none"
          spellCheck={false}
          maxLength={16}
        />
        <Button type="submit" variant="primary" busy={busy}>
          Create project
        </Button>
      </div>
      <p id={hint} className="text-xs text-fg-muted">
        3 to 16 lowercase letters and digits, starting with a letter. It cannot be changed later.
      </p>
      <PlanChoice
        {...choice}
        without={side.staff ? "The usual limits, which you can change afterwards." : undefined}
      />
      {error && <Notice tone="danger">{error}</Notice>}
    </form>
  );
}

function Rename({ customer, onChange }: { customer: Customer; onChange: () => Promise<unknown> }) {
  const transport = useTransport();
  const [name, setName] = useState(customer.name);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();

  async function save(event: FormEvent) {
    event.preventDefault();
    setBusy(true);
    setError(undefined);
    try {
      await createClient(CustomerService, transport).renameCustomer({ id: customer.id, name });
      await onChange();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Card title="Name">
      <form onSubmit={save} className="flex flex-col gap-3">
        <div className="grid gap-3 sm:grid-cols-[1fr_auto] sm:items-end">
          <Field
            label="The customer's name"
            required
            maxLength={100}
            value={name}
            onChange={(e) => setName(e.target.value)}
          />
          <Button type="submit" busy={busy} disabled={name.trim() === customer.name}>
            Save name
          </Button>
        </div>
        {error && <Notice tone="danger">{error}</Notice>}
      </form>
    </Card>
  );
}

function Remove({ customer }: { customer: Customer }) {
  const transport = useTransport();
  const stepUp = useStepUp();
  const navigate = useNavigate();
  const queries = useQueryClient();
  const [asking, setAsking] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();

  async function remove() {
    setBusy(true);
    setError(undefined);
    try {
      const customers = createClient(CustomerService, transport);
      await stepUp(() => customers.removeCustomer({ id: customer.id }));
      await navigate({ to: "/console/customers" });
      // The list there would still have the customer from before.
      await queries.invalidateQueries();
    } catch (e) {
      if (!(e instanceof StepUpCancelled)) setError(errorMessage(e));
      setBusy(false);
    }
  }

  return (
    <Card title="Remove this customer">
      <div className="flex flex-col gap-3">
        <p className="text-sm text-fg-muted">
          {customer.projects > 0
            ? "It still has projects: remove them, or move them, first."
            : "Its people lose their access. Their accounts stay, as they may be in other customers."}
        </p>
        {error && <Notice tone="danger">{error}</Notice>}
        {customer.projects === 0 && (
          <div className="flex flex-wrap gap-2">
            {asking ? (
              <>
                <Button variant="danger" busy={busy} onClick={() => void remove()}>
                  Remove {customer.name}
                </Button>
                <Button onClick={() => setAsking(false)} disabled={busy}>
                  Keep
                </Button>
              </>
            ) : (
              <Button onClick={() => setAsking(true)}>Remove customer</Button>
            )}
          </div>
        )}
      </div>
    </Card>
  );
}
