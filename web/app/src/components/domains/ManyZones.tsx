// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { type ZoneOfProject, ZoneService } from "@innkeeper/api";
import { Card, EmptyState, Field, Notice, SelectField } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { Network } from "lucide-react";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { howMany } from "../../lib/resellers.ts";
import { ChangeZones } from "./ChangeZones.tsx";
import { Tick, TickAll } from "./Chosen.tsx";

/**
 * The DNS of all domains that somebody sees, and one change for as many of them as they tick (ADR-0068,
 * decision 23).
 */
export function ManyZones({
  resellerId = "",
  whose = false,
}: {
  resellerId?: string;
  /** Domains of several customers are in it. */
  whose?: boolean;
}) {
  const { data, error, isPending, refetch } = useQuery(ZoneService.method.listAllZones, {
    resellerId,
  });
  const [search, setSearch] = useState("");
  const [leads, setLeads] = useState("");
  const [chosen, setChosen] = useState<ReadonlySet<string>>(new Set());
  const all = data?.zones ?? [];
  const words = search.trim().toLowerCase();
  const shown = all.filter(
    (z) =>
      (words === "" ||
        [z.name, z.projectName, z.customerName].some((t) => t.toLowerCase().includes(words))) &&
      (leads === "" || z.addresses.includes(leads)),
  );
  const can = shown.filter((z) => z.canChange);
  const canAny = all.some((z) => z.canChange);
  return (
    <>
      <Card title="Domains">
        <div className="flex flex-col gap-4">
          {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
          {isPending && <p className="text-fg-muted">Loading…</p>}
          {data && all.length === 0 && (
            <EmptyState icon={<Network size={28} />} title="No domains yet">
              Domains whose DNS is here are listed here. Each is added in its project, under
              Domains.
            </EmptyState>
          )}
          {all.length > 1 && (
            <div className="grid gap-3 sm:grid-cols-2">
              <Field
                label="Search"
                type="search"
                placeholder={whose ? "Domain, project or customer" : "Domain or project"}
                autoComplete="off"
                value={search}
                onChange={(e) => setSearch(e.target.value)}
              />
              <SelectField
                label="Leads to"
                hint="By the address of the domain itself."
                value={leads}
                onChange={(e) => setLeads(e.target.value)}
              >
                <option value="">Anywhere</option>
                {addressesOf(all).map(([address, n]) => (
                  <option key={address} value={address}>
                    {address} ({howMany(n, "domain", "domains")})
                  </option>
                ))}
              </SelectField>
            </div>
          )}
          {all.length > 0 && shown.length === 0 && (
            <p className="text-fg-muted">None of the domains is like that.</p>
          )}
          {shown.length > 0 && (
            <>
              {canAny && (
                <TickAll ids={can.map((z) => z.id)} chosen={chosen} onChoose={setChosen} />
              )}
              <ul aria-label="Domains" className="divide-y divide-line">
                {shown.map((z) => (
                  <li key={z.id} className="flex items-start gap-3 py-2">
                    {canAny && (
                      <Tick
                        label={`Choose ${z.name}`}
                        id={z.id}
                        chosen={chosen}
                        onChoose={setChosen}
                        disabled={!z.canChange}
                      />
                    )}
                    <div className="min-w-0">
                      <Link
                        to="/panel/projects/$projectId/{-$section}/{-$item}/{-$part}"
                        params={{ projectId: z.projectId, section: "domains", item: z.name }}
                        className="font-medium break-all underline-offset-4 hover:underline"
                      >
                        {z.name}
                      </Link>
                      <p className="text-xs break-words text-fg-muted">
                        {[
                          whose && z.customerName,
                          `project ${z.projectName}`,
                          z.addresses.length > 0 && `leads to ${z.addresses.join(", ")}`,
                        ]
                          .filter(Boolean)
                          .join(" · ")}
                      </p>
                    </div>
                  </li>
                ))}
              </ul>
            </>
          )}
        </div>
      </Card>
      {canAny && (
        <ChangeZones
          // One that a search hides does not change unseen.
          zones={can.filter((z) => chosen.has(z.id))}
          from={leads}
          onDone={refetch}
        />
      )}
    </>
  );
}

/** The addresses to which domains lead, those with the most first. */
function addressesOf(zones: ZoneOfProject[]): [string, number][] {
  const count = new Map<string, number>();
  for (const a of zones.flatMap((z) => z.addresses)) count.set(a, (count.get(a) ?? 0) + 1);
  return [...count].sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0]));
}
