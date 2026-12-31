// SPDX-License-Identifier: AGPL-3.0-only

import { createConnectQueryKey, useQuery } from "@connectrpc/connect-query";
import {
  DnssecState,
  type ListZonesResponse,
  type OwnDomain,
  OwnDomainService,
  OwnDomainState,
  type Site,
  type Subscription,
  type Zone,
  ZoneService,
  ZoneUse,
} from "@innkeeper/api";
import {
  Aside,
  Badge,
  Button,
  buttonClasses,
  Card,
  type Check,
  Checks,
  Columns,
  Notice,
  PageHead,
  textLink,
} from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { useState } from "react";
import { type DomainRow, isUnder, whereItLeads } from "../../../lib/domainList.ts";
import { errorMessage } from "../../../lib/errors.ts";
import { capital, formatDate, inWords } from "../../../lib/format.ts";
import { projectPath, sectionParams } from "../../../lib/projects.ts";
import { isStaff, useCurrentUser } from "../../../lib/session.ts";
import type { Adding } from "../../../lib/windows.ts";
import { describeDnssec } from "../../../lib/zones.ts";
import { Leads, OwnNews } from "../../domains/OwnDomainPage.tsx";
import { AGAIN } from "../../domains/OwnDomains.tsx";
import { isMoving } from "../../domains/target.ts";
import { AddWindow } from "../add/AddWindow.tsx";
import { DnssecParts } from "../Dnssec.tsx";
import { SectionLink } from "../ProjectNav.tsx";
import { DomainBadges } from "./DomainList.tsx";
import { ZoneLately } from "./Lately.tsx";
import { LeadIt, LookAgain, Records, RemoveZone, type ZoneTool } from "./Records.tsx";
import { Registration, WithOthers } from "./Registration.tsx";

/** Everything about one domain: where it leads, what is under it, its mail, whose it is, and until when (ADR-0082). */
export function OneDomain({
  projectId,
  customerId,
  row,
  zones,
  sites,
  contracts,
  knows,
  sold,
  canManage,
  canPay,
  onChange,
  onRemoved,
}: {
  projectId: string;
  customerId: string;
  row: DomainRow;
  zones: ListZonesResponse;
  sites: Site[];
  contracts: Subscription[];
  /** Whether they may know of registrations. */
  knows: boolean;
  /** Whether the host sells domains. */
  sold: boolean;
  canManage: boolean;
  /** Whether they may change what is with the registry. */
  canPay: boolean;
  onChange: () => Promise<unknown>;
  onRemoved: () => void;
}) {
  const staff = isStaff(useCurrentUser().data);
  const { zone: z, own } = row;
  const queries = useQueryClient();
  const [tool, setTool] = useState<{ which: ZoneTool; seen?: number }>();
  const got = useQuery(ZoneService.method.getZone, { zoneId: z?.id ?? "" }, { enabled: !!z });
  const { data, refetch } = got;
  const reg = useQuery(
    OwnDomainService.method.readOwnDomain,
    { customerId, id: own?.id ?? "" },
    {
      enabled: !!own,
      refetchInterval: (q) =>
        q.state.data?.domain && isMoving(q.state.data.domain) ? AGAIN : false,
    },
  );
  const d = reg.data?.domain;
  const changed = async () => {
    await Promise.all([
      own && reg.refetch(),
      z && refetch(),
      onChange(),
      queries.invalidateQueries({
        queryKey: createConnectQueryKey({
          schema: ZoneService.method.listZoneVersions,
          cardinality: undefined,
        }),
      }),
    ]);
  };
  const part = d &&
    reg.data && { customerId, data: reg.data, domain: d, canManage: canPay, onChange: changed };
  const led = z?.use === ZoneUse.USED;
  // Whoever registered it here has nothing to enter anywhere: it leads here by itself.
  const byThem = !!z && !own && !led;
  const open = (which: ZoneTool, seen?: number) => setTool({ which, seen });
  return (
    <>
      <PageHead
        title={row.name}
        back={
          <SectionLink projectId={projectId} section="domains">
            Domains
          </SectionLink>
        }
        status={<DomainBadges row={row} />}
        actions={
          <>
            {row.sites.length > 0 && whereItLeads(row).tone === "success" && (
              <a
                href={`https://${row.name}/`}
                target="_blank"
                rel="noreferrer"
                className={buttonClasses()}
              >
                Look at the site
              </a>
            )}
            {row.mail && (
              <Link
                to={projectPath}
                params={{ ...sectionParams(projectId, "email"), item: row.name }}
                className={buttonClasses()}
              >
                Its mail
              </Link>
            )}
          </>
        }
      />
      {staff && z?.message && <Notice tone="danger">{z.message}</Notice>}
      {got.error && <Notice tone="danger">{errorMessage(got.error)}</Notice>}
      {reg.error && <Notice tone="danger">{errorMessage(reg.error)}</Notice>}
      {part && <OwnNews {...part} says={false} />}
      {z?.dnssec?.state === DnssecState.WRONG && (
        <Card title="Its signature does not fit (DNSSEC)">
          <DnssecParts zone={z} canManage={canManage} onChange={changed} />
        </Card>
      )}
      {byThem && (
        <LeadIt
          zone={z}
          nameServers={zones.nameServers}
          oneAddress={zones.oneAddress}
          canManage={canManage}
          onChange={changed}
        />
      )}
      <Columns
        beside={
          <>
            {part && d && !d.move && (
              <Registration {...part} contract={contracts.find((s) => s.id === d.subscriptionId)} />
            )}
            {!own && knows && (
              <WithOthers
                projectId={projectId}
                customerId={customerId}
                name={row.name}
                sold={sold}
              />
            )}
            {z && (
              <Safe
                zone={z}
                name={row.name}
                sites={sites}
                own={own}
                canManage={canManage}
                onChange={changed}
              />
            )}
            {z && <ZoneLately zone={z} onSee={(v) => open("history", v)} />}
          </>
        }
      >
        {z && !data && !got.error && <p className="text-fg-muted">Loading…</p>}
        {z && data && (
          <Records
            zone={data.zone ?? z}
            records={data.records}
            siteRecords={data.siteRecords}
            mailRecords={data.mailRecords}
            elsewhere={data.elsewhere}
            canManage={canManage}
            tool={tool?.which}
            seen={tool?.seen}
            onTool={(which) => setTool(which && { which })}
            onSaved={changed}
          />
        )}
        {!z && part && d?.state === OwnDomainState.THERE && (
          <Card title="Where it leads">
            <Leads {...part} />
          </Card>
        )}
        {!z && (
          <NotHere
            projectId={projectId}
            row={row}
            canAdd={canManage && !own && zones.nameServers.length > 0}
          />
        )}
      </Columns>
      {z && canManage && (
        <RemoveZone zone={z} own={!!own} onRemoved={onChange} onBack={onRemoved} />
      )}
    </>
  );
}

/** One whose DNS is at another provider: what has it here, and what to enter there is with each of them. */
function NotHere({
  projectId,
  row,
  canAdd,
}: {
  projectId: string;
  row: DomainRow;
  canAdd: boolean;
}) {
  const [adding, setAdding] = useState<Adding>();
  if (row.sites.length === 0 && !row.mail) return null;
  const at = (section: "sites" | "email", item: string) => ({
    to: projectPath,
    params: { ...sectionParams(projectId, section), item },
  });
  return (
    <Card title="What uses it">
      <div className="flex flex-col gap-4 text-sm">
        <ul aria-label={`What uses ${row.name}`} className="divide-y divide-line">
          {row.sites.map((name) => (
            <li key={name} className="flex flex-wrap items-center justify-between gap-3 py-2.5">
              <span>
                The site <strong className="font-semibold">{name}</strong>
              </span>
              <Link {...at("sites", name)} className={textLink}>
                {row.waits === name ? "What to enter" : "To the site"}
              </Link>
            </li>
          ))}
          {row.mail && (
            <li className="flex flex-wrap items-center justify-between gap-3 py-2.5">
              <span>
                {row.mailboxes === 1
                  ? "One mailbox"
                  : `Its mail, with ${inWords(row.mailboxes)} mailboxes`}
              </span>
              <Link {...at("email", row.name)} className={textLink}>
                What to enter for it
              </Link>
            </li>
          )}
        </ul>
        <p className="text-fg-muted">
          Its DNS is at another provider, and can stay there. If it is here, all that sites and mail
          need is entered by itself.
        </p>
        {canAdd && (
          <div>
            <Button onClick={() => setAdding({ what: "domain", projectId, name: row.name })}>
              Bring its DNS here…
            </Button>
          </div>
        )}
      </div>
      <AddWindow add={adding} onClose={() => setAdding(undefined)} />
    </Card>
  );
}

/** Whether somebody could lead it elsewhere on the way, and whether nobody can listen: DNSSEC and certificates. */
function Safe({
  zone: z,
  name,
  sites,
  own,
  canManage,
  onChange,
}: {
  zone: Zone;
  name: string;
  sites: Site[];
  own: OwnDomain | undefined;
  canManage: boolean;
  onChange: () => Promise<unknown>;
}) {
  const [open, setOpen] = useState(false);
  const checks = safeChecks(z, name, sites, !!own);
  const used = z.use === ZoneUse.USED;
  if (checks.length === 0 && !used) return null;
  const s = z.dnssec && describeDnssec(z.dnssec.state);
  const signs = checks.some((c) => c.id === "dnssec");
  return (
    <Card title="Safe on the way">
      <div className="flex flex-col gap-4">
        <Checks
          label={`How safe ${name} is`}
          checks={checks.map((c) =>
            c.id === "dnssec"
              ? {
                  ...c,
                  action: (
                    <button type="button" className={textLink} onClick={() => setOpen(true)}>
                      {z.dnssec?.state === DnssecState.OFF && canManage ? "Turn it on…" : "More"}
                    </button>
                  ),
                }
              : c,
          )}
        />
        {/* One that does not lead here yet has it with what to do for that. */}
        {used && <LookAgain zone={z} canManage={canManage} onChange={onChange} />}
      </div>
      {signs && (
        <Aside
          open={open}
          title="Signed (DNSSEC)"
          description={s && <Badge tone={s.tone}>{s.label}</Badge>}
          onClose={() => setOpen(false)}
        >
          <DnssecParts zone={z} canManage={canManage} onChange={onChange} />
          {/* While somebody waits for the registry, to see whether it knows by now. */}
          {(z.dnssec?.state === DnssecState.WAITING || z.dnssec?.state === DnssecState.LEAVING) && (
            <LookAgain zone={z} canManage={canManage} onChange={onChange} />
          )}
        </Aside>
      )}
    </Card>
  );
}

/** What there is to say of a domain that leads here: nothing of one that does not, as it all comes after that. */
export function safeChecks(z: Zone, name: string, sites: Site[], own: boolean): Check[] {
  const all: Check[] = [];
  const used = z.use === ZoneUse.USED || z.use === ZoneUse.PARTLY;
  switch (z.dnssec?.state) {
    case DnssecState.PROTECTED:
      all.push({
        id: "dnssec",
        state: "good",
        title: "Nobody can lead it elsewhere on the way",
        children: "It is signed (DNSSEC).",
      });
      break;
    case DnssecState.OFF:
      if (used) {
        all.push({
          id: "dnssec",
          state: "better",
          title: "It is not signed",
          children: "With DNSSEC, nobody can lead visitors or mail elsewhere on the way.",
        });
      }
      break;
    case DnssecState.WAITING:
      all.push({
        id: "dnssec",
        state: "better",
        title: "It is signed, and its registry does not know that yet",
        children: own
          ? "We tell the registry. That can take a day."
          : "There is a line to enter where you registered it.",
      });
      break;
    case DnssecState.LEAVING:
      all.push({
        id: "dnssec",
        state: "better",
        title: "Its signature is being taken away",
        children: "That takes some days.",
      });
      break;
  }
  if (!used) return all;
  const names = sites.flatMap((s) => s.domains).filter((d) => isUnder(d.name, name) && !d.proof);
  const without = names.filter((d) => !d.certificateNotAfter);
  const first = names
    .map((d) => d.certificateNotAfter)
    .filter((t) => t !== undefined)
    .sort((a, b) => Number(a.seconds - b.seconds))[0];
  if (names.length > 0 && without.length === 0) {
    all.push({
      id: "certificates",
      state: "good",
      title: names.length === 1 ? "It has a certificate" : "Certificates for all its names",
      children: `They renew by themselves${first ? `. The first runs until ${formatDate(first)}` : ""}.`,
    });
  } else if (without.length > 0) {
    const [one] = without;
    all.push({
      id: "certificates",
      state: "better",
      title:
        without.length === 1
          ? `${one?.name} has no certificate yet`
          : `${capital(inWords(without.length))} of its names have no certificate yet`,
      children: "It comes with the first visit.",
    });
  }
  return all;
}
