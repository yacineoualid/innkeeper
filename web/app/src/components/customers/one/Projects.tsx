// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { type Account, type Customer, CustomerService, HostingService } from "@innkeeper/api";
import { Badge, Button, Card, Field, Notice, SelectField } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { type FormEvent, useId, useState } from "react";
import { errorMessage } from "../../../lib/errors.ts";
import { checkName, describeLimits, describeState } from "../../../lib/hosting.ts";
import { useSide } from "../../../lib/side.tsx";
import { StepUpCancelled } from "../../../lib/stepup.ts";
import { PlanChoice, usePlanChoice } from "../../plans/PlanChoice.tsx";
import { useStepUp } from "../../StepUp.tsx";

/** Their projects, with forms to make one, to move one, and to bring one here. */
export function Projects({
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
