// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  type Account,
  CustomerService,
  type GetOldServerResponse,
  HostingService,
  ResellerService,
} from "@innkeeper/api";
import { Button, Card, Notice, SelectField } from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { type FormEvent, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formerResellers } from "../../lib/oldServers.ts";
import { can, Permission, useCurrentUser } from "../../lib/session.ts";
import { Feature, useInstallation } from "../../lib/setup.ts";
import { StepUpCancelled } from "../../lib/stepup.ts";
import { useStepUp } from "../StepUp.tsx";

/** How many go in one request. */
const atOnce = 200;

/**
 * Whose the accounts were on the old server, to give them to the same people here (ADR-0068,
 * decision 22). Nothing where nobody was a reseller there.
 */
export function OldResellers({ data }: { data: GetOldServerResponse }) {
  const me = useCurrentUser().data;
  const offered = useInstallation().data?.features.includes(Feature.Resellers) ?? false;
  const former = formerResellers(data.accounts);
  const enabled = offered && can(me, Permission.CustomersManage) && former.length > 0;
  const projects = useQuery(HostingService.method.listAccounts, {}, { enabled });
  const customers = useQuery(CustomerService.method.listCustomers, {}, { enabled });
  if (!enabled) return null;
  const error = projects.error ?? customers.error;
  const resellers = customers.data?.customers.filter((c) => c.reseller) ?? [];
  return (
    <Card
      title="Resellers over there"
      description="Some accounts belonged to a reseller. Once they are here, you can give them all to that reseller at once."
    >
      <div className="flex flex-col gap-4">
        {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
        {customers.data && resellers.length === 0 && (
          <Notice tone="info">
            Nobody is a reseller here yet. Add a customer for each of them, and make them a reseller
            on the customer’s page:{" "}
            <Link to="/console/customers" className="font-medium underline">
              Customers
            </Link>
            .
          </Notice>
        )}
        {projects.data && customers.data && (
          <ul aria-label="Resellers over there" className="divide-y divide-line">
            {former.map((f) => (
              <Former
                key={f.name}
                name={f.name}
                accounts={f.accounts.length}
                here={projects.data.accounts.filter((p) =>
                  f.accounts.some((a) => a.move?.projectId === p.id),
                )}
                resellers={resellers}
              />
            ))}
          </ul>
        )}
      </div>
    </Card>
  );
}

function Former({
  name,
  accounts,
  here,
  resellers,
}: {
  name: string;
  /** How many accounts they had over there. */
  accounts: number;
  /** Those that are projects here. */
  here: Account[];
  resellers: { id: string; name: string }[];
}) {
  const transport = useTransport();
  const stepUp = useStepUp();
  const queries = useQueryClient();
  const [to, setTo] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const [stayed, setStayed] = useState<{ name: string; problem: string }[]>([]);
  const open = here.filter((p) => p.resellerId === "");
  const given = here.length - open.length;
  // Who has a customer already goes with all that this one has.
  const customerIds = [...new Set(open.map((p) => p.customerId).filter(Boolean))];
  const projectIds = open.filter((p) => p.customerId === "").map((p) => p.id);
  const all = (n: number, one: string, many: string) => `${n} ${n === 1 ? one : many}`;

  async function give(event: FormEvent) {
    event.preventDefault();
    setBusy(true);
    setError(undefined);
    setStayed([]);
    const left: { name: string; problem: string }[] = [];
    try {
      const client = createClient(ResellerService, transport);
      for (let i = 0; i < customerIds.length; i += atOnce) {
        const ids = customerIds.slice(i, i + atOnce);
        const res = await stepUp(() => client.giveCustomers({ customerIds: ids, resellerId: to }));
        left.push(...res.customers.filter((c) => c.problem !== ""));
      }
      for (let i = 0; i < projectIds.length; i += atOnce) {
        const ids = projectIds.slice(i, i + atOnce);
        const res = await stepUp(() => client.giveToReseller({ projectIds: ids, resellerId: to }));
        left.push(...res.projects.filter((p) => p.problem !== ""));
      }
    } catch (e) {
      if (!(e instanceof StepUpCancelled)) setError(errorMessage(e));
    } finally {
      await queries.invalidateQueries();
      setStayed(left);
      setBusy(false);
    }
  }

  return (
    <li className="flex flex-col gap-3 py-3">
      <div>
        <p className="font-medium break-words">{name}</p>
        <p className="text-sm text-fg-muted">
          {[
            `${all(accounts, "account", "accounts")} over there`,
            `${here.length === 0 ? "none" : here.length} here`,
            given > 0 && `${given} with a reseller`,
          ]
            .filter(Boolean)
            .join(", ")}
          .
        </p>
      </div>
      {open.length > 0 && resellers.length > 0 && (
        <form
          aria-label={`Give the accounts of ${name} to a reseller`}
          onSubmit={give}
          className="flex flex-col gap-3"
        >
          <div className="grid gap-3 sm:grid-cols-[1fr_auto] sm:items-end">
            <SelectField
              label={`Who ${name} is here`}
              value={to}
              onChange={(e) => setTo(e.target.value)}
            >
              <option value="">Choose one</option>
              {resellers.map((r) => (
                <option key={r.id} value={r.id}>
                  {r.name}
                </option>
              ))}
            </SelectField>
            <Button type="submit" busy={busy} disabled={to === ""}>
              Give them {all(open.length, "project", "projects")}
            </Button>
          </div>
          {to !== "" && (
            <p className="text-sm text-fg-muted">
              {projectIds.length > 0 &&
                `${projectIds.length === 1 ? "One project gets a customer" : `${projectIds.length} projects get a customer each`}, named after its domain, whom the reseller then invites. `}
              {customerIds.length > 0 &&
                `${customerIds.length === 1 ? "One is a customer here already, and goes" : `${customerIds.length} are customers here already, and go`} with all that they have.`}
            </p>
          )}
        </form>
      )}
      {error && <Notice tone="danger">{error}</Notice>}
      {stayed.length > 0 && (
        <Notice
          tone="warning"
          title={stayed.length === 1 ? "One stayed with you" : `${stayed.length} stayed with you`}
        >
          <ul className="list-disc ps-5">
            {stayed.map((s) => (
              <li key={`${s.name} ${s.problem}`} className="break-words">
                {s.name || "Something"}: {s.problem}
              </li>
            ))}
          </ul>
        </Notice>
      )}
    </li>
  );
}
