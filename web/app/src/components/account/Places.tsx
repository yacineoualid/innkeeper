// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { HostingService, PeopleService } from "@innkeeper/api";
import { Button, Card, Notice } from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { mayDo } from "../../lib/people.ts";
import { isStaff, useCurrentUser } from "../../lib/session.ts";
import { StepUpCancelled } from "../../lib/stepup.ts";
import type { Place } from "../people/People.tsx";
import { useStepUp } from "../StepUp.tsx";

/** The customers that somebody is in, and the projects where they are a guest, with a way out. */
export function Places() {
  const me = useCurrentUser().data;
  // Staff see all projects, so theirs do not tell where they are guests.
  const guest = me?.guest && !isStaff(me);
  const { data } = useQuery(HostingService.method.listAccounts, {}, { enabled: !!guest });
  const customers = me?.customers ?? [];
  const mine = new Set(customers.map((c) => c.customerId));
  const projects = guest ? (data?.accounts ?? []).filter((a) => !mine.has(a.customerId)) : [];
  if (customers.length + projects.length === 0) return null;
  return (
    <Card title="Where you have access">
      <ul
        aria-label="Where you have access"
        className="divide-y divide-line border-y border-line text-sm"
      >
        {customers.map((c) => (
          <PlaceItem
            key={c.customerId}
            name={c.name}
            as={mayDo({ id: c.role, name: c.role, description: "" }).label}
            place={{ customerId: c.customerId }}
          />
        ))}
        {projects.map((p) => (
          <PlaceItem
            key={p.id}
            name={p.customerName ? `${p.name}, of ${p.customerName}` : p.name}
            as="Only this project, as a guest"
            place={{ projectId: p.id }}
          />
        ))}
      </ul>
    </Card>
  );
}

function PlaceItem({ name, as, place }: { name: string; as: string; place: Place }) {
  const transport = useTransport();
  const stepUp = useStepUp();
  const queries = useQueryClient();
  const [asking, setAsking] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();

  async function leave() {
    setBusy(true);
    setError(undefined);
    try {
      const people = createClient(PeopleService, transport);
      await stepUp(() => people.leave(place));
      await queries.invalidateQueries();
    } catch (e) {
      if (!(e instanceof StepUpCancelled)) setError(errorMessage(e));
      setBusy(false);
    }
  }

  return (
    <li className="flex flex-col gap-3 py-3">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="min-w-0">
          <p className="font-medium break-words">{name}</p>
          <p className="text-fg-muted">{as}</p>
        </div>
        {!asking && (
          <Button onClick={() => setAsking(true)} aria-label={`Leave ${name}`}>
            Leave
          </Button>
        )}
      </div>
      {error && <Notice tone="danger">{error}</Notice>}
      {asking && (
        <Notice tone="warning">
          <div className="flex flex-col gap-3">
            <p>
              You lose access at once, and only an invitation brings it back. SSH keys that you
              added stay until somebody removes them.
            </p>
            <div className="flex flex-wrap gap-2">
              <Button variant="danger" busy={busy} onClick={() => void leave()}>
                Leave {name}
              </Button>
              <Button onClick={() => setAsking(false)} disabled={busy}>
                Stay
              </Button>
            </div>
          </div>
        </Notice>
      )}
    </li>
  );
}
