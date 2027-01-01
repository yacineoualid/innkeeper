// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { DnssecState, type Zone, ZoneService, ZoneUse } from "@innkeeper/api";
import { Badge, Button, Card, EmptyState, Notice } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { Network, Plus } from "lucide-react";
import { useState } from "react";
import { useAsked } from "../../lib/asked.ts";
import { errorMessage } from "../../lib/errors.ts";
import { isStaff, useCurrentUser } from "../../lib/session.ts";
import type { Adding } from "../../lib/windows.ts";
import { describeUse, describeZoneState, zoneRefreshInterval } from "../../lib/zones.ts";
import { AddWindow } from "./add/AddWindow.tsx";
import { RemovedLately } from "./RemovedLately.tsx";
import { ZoneEditor } from "./ZoneEditor.tsx";

/** The domains whose DNS is here (ADR-0036). */
export function Domains({ projectId, canManage }: { projectId: string; canManage: boolean }) {
  const staff = isStaff(useCurrentUser().data);
  const transport = useTransport();
  const { data, error, isPending, refetch } = useQuery(
    ZoneService.method.listZones,
    { projectId },
    { refetchInterval: (query) => zoneRefreshInterval(query.state.data?.zones ?? []) },
  );
  const [opened, setOpened] = useState<string>();
  const [adding, setAdding] = useState<Adding>();
  const zones = data?.zones ?? [];
  const zone = zones.find((z) => z.id === opened);
  useAsked("domain", ({ which }) => setOpened(zones.find((z) => z.name === which)?.id), !!data);
  if (data && zone) {
    return (
      <ZoneEditor
        key={zone.id}
        zone={zone}
        nameServers={data.nameServers}
        oneAddress={data.oneAddress}
        canManage={canManage}
        onChange={refetch}
        onBack={() => setOpened(undefined)}
      />
    );
  }
  const ready = !!data && data.nameServers.length > 0;
  return (
    <Card
      title="Domains"
      description="The DNS of your domains: where their sites, mail and everything else are. A domain whose DNS stays at another provider needs nothing here."
    >
      <div className="flex flex-col gap-4">
        {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
        {isPending && <p className="text-fg-muted">Loading…</p>}
        {data && !ready && (
          <EmptyState icon={<Network size={28} />} title="There are no name servers yet">
            {staff ? (
              <>
                Give this installation's name servers their names in the{" "}
                <Link to="/console/settings" className="underline underline-offset-4">
                  settings
                </Link>
                , under Server identity. Then domains can have their DNS here.
              </>
            ) : (
              "Your host has no name servers, so the DNS of your domains stays where it is."
            )}
          </EmptyState>
        )}
        {ready && zones.length === 0 && (
          <EmptyState icon={<Network size={28} />} title="No domains yet">
            One that you have goes on as it is: we look for what is in its DNS, and take it along.
          </EmptyState>
        )}
        {zones.length > 0 && (
          <ul aria-label="Domains" className="divide-y divide-line">
            {zones.map((z) => (
              <ZoneItem key={z.id} zone={z} staff={staff} onOpen={() => setOpened(z.id)} />
            ))}
          </ul>
        )}
        {zones.length > 1 && canManage && (
          <p className="text-sm">
            <Link
              to={staff ? "/console/domains" : "/panel/dns"}
              className="underline underline-offset-4"
            >
              Change the same in several domains
            </Link>
          </p>
        )}
        {ready && canManage && (
          <RemovedLately
            removed={data.removed.map((z) => ({
              ...z,
              had: z.records === 1 ? "1 record" : `${z.records} records`,
            }))}
            onPutBack={async (zoneId) => {
              const res = await createClient(ZoneService, transport).putZoneBack({ zoneId });
              await refetch();
              setOpened(res.zone?.id);
            }}
          />
        )}
        {ready && canManage && (
          <div>
            <Button variant="primary" onClick={() => setAdding({ what: "domain", projectId })}>
              <Plus aria-hidden size={16} />
              Add a domain
            </Button>
          </div>
        )}
      </div>
      <AddWindow add={adding} onClose={() => setAdding(undefined)} />
    </Card>
  );
}

function ZoneItem({ zone: z, staff, onOpen }: { zone: Zone; staff: boolean; onOpen: () => void }) {
  const use = describeUse(z.use);
  const state = describeZoneState(z.state);
  return (
    <li className="flex flex-col gap-1 py-3">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex flex-wrap items-center gap-2">
          <h3 className="font-medium break-all">{z.name}</h3>
          <Badge tone={use.tone}>{use.label}</Badge>
          {state.tone !== "success" && <Badge tone={state.tone}>{state.label}</Badge>}
          {z.dnssec?.state === DnssecState.WRONG && z.use === ZoneUse.USED && (
            <Badge tone="danger">DNSSEC does not fit</Badge>
          )}
          {z.dnssec?.state === DnssecState.PROTECTED && <Badge tone="success">DNSSEC</Badge>}
        </div>
        <Button aria-label={`Open ${z.name}`} onClick={onOpen}>
          Open
        </Button>
      </div>
      <p className="text-fg-muted">{z.records === 1 ? "1 record" : `${z.records} records`}</p>
      {staff && z.message && <p className="text-danger-fg">{z.message}</p>}
    </li>
  );
}
