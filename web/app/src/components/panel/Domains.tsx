// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  AgainService,
  MailService,
  OwnDomainService,
  SiteService,
  SubscriptionService,
  ZoneService,
} from "@innkeeper/api";
import { Button, EmptyState, Notice, PageHead } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { Network, Plus } from "lucide-react";
import { useState } from "react";
import { domainRows, elsewhereOf } from "../../lib/domainList.ts";
import { errorMessage } from "../../lib/errors.ts";
import { capital, inWords } from "../../lib/format.ts";
import { useItem } from "../../lib/items.ts";
import {
  can,
  customersWith,
  isStaff,
  Permission,
  type PermissionName,
  useCurrentUser,
} from "../../lib/session.ts";
import { Feature, useInstallation } from "../../lib/setup.ts";
import type { Adding } from "../../lib/windows.ts";
import { zoneRefreshInterval } from "../../lib/zones.ts";
import { AGAIN } from "../domains/OwnDomains.tsx";
import { isMoving } from "../domains/target.ts";
import { AddWindow } from "./add/AddWindow.tsx";
import { DomainList, WaitForThem } from "./domains/DomainList.tsx";
import { OneDomain } from "./domains/OneDomain.tsx";
import { RemovedLately } from "./RemovedLately.tsx";

const plain = "underline underline-offset-4";

/**
 * The domains of a project: those whose DNS is here (ADR-0036), those that were registered here (ADR-0053), and those
 * that a site or a mailbox has and that are elsewhere (ADR-0082). item is the one that is open.
 */
export function Domains({
  projectId,
  customerId = "",
  canManage,
  item,
}: {
  projectId: string;
  /** Whose the project is; empty for the host's own. */
  customerId?: string;
  canManage: boolean;
  item?: string;
}) {
  const me = useCurrentUser().data;
  const staff = isStaff(me);
  const transport = useTransport();
  const sells = useInstallation().data?.features.includes(Feature.Commerce) ?? false;
  const may = (p: PermissionName) =>
    sells &&
    customerId !== "" &&
    (staff ? !!me && can(me, p) : customersWith(me, p).some((c) => c.customerId === customerId));
  const knows = may(Permission.BillingRead);
  const canPay = may(Permission.BillingManage);
  const { data, error, isPending, refetch } = useQuery(
    ZoneService.method.listZones,
    { projectId },
    { refetchInterval: (query) => zoneRefreshInterval(query.state.data?.zones ?? []) },
  );
  const quiet = { retry: false } as const;
  const sites = useQuery(SiteService.method.listSites, { projectId }, quiet);
  const mail = useQuery(MailService.method.listMail, { projectId }, quiet);
  const own = useQuery(
    OwnDomainService.method.listOwnDomains,
    { customerId },
    {
      ...quiet,
      enabled: knows,
      refetchInterval: (q) => (q.state.data?.domains.some(isMoving) ? AGAIN : false),
    },
  );
  const contracts =
    useQuery(
      SubscriptionService.method.listSubscriptions,
      { customerId },
      { ...quiet, enabled: knows && (own.data?.domains.length ?? 0) > 0 },
    ).data?.subscriptions ?? [];
  const goods = useQuery(
    AgainService.method.listGoods,
    { customerId },
    { ...quiet, enabled: canPay && !staff },
  ).data;
  const open = useItem(projectId, "domains");
  const [adding, setAdding] = useState<Adding>();

  if (!data) {
    return (
      <>
        <PageHead title={item ?? "Domains"} />
        {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
        {isPending && <p className="text-fg-muted">Loading…</p>}
      </>
    );
  }
  const rows = domainRows({
    projectId,
    zones: data.zones,
    own: own.data?.domains,
    sites: sites.data?.sites,
    mail: mail.data,
  });
  const row = item ? rows.find((r) => r.name === item) : undefined;
  const changed = async () => {
    await Promise.all([refetch(), sites.refetch(), knows && own.refetch()]);
  };
  if (row) {
    return (
      <OneDomain
        key={row.name}
        projectId={projectId}
        customerId={customerId}
        row={row}
        zones={data}
        sites={sites.data?.sites ?? []}
        contracts={contracts}
        knows={knows}
        sold={!!goods?.domains}
        canManage={canManage}
        canPay={canPay}
        onChange={changed}
        onRemoved={() => open()}
      />
    );
  }
  // One that is only registered here, or that a site has, comes a moment later.
  const waits = !!item && (sites.isPending || mail.isPending || (knows && own.isPending));
  const servers = data.nameServers.length > 0;
  const canAdd = canManage && (servers || (goods?.domains ?? false));
  const others = elsewhereOf(own.data?.domains ?? [], projectId);
  return (
    <>
      <PageHead
        title="Domains"
        actions={
          canAdd && (
            <Button
              variant="primary"
              size="md"
              onClick={() => setAdding({ what: "domain", projectId })}
            >
              <Plus aria-hidden size={16} />
              Add a domain
            </Button>
          )
        }
      >
        {rows.length > 0
          ? `${number(rows.length)}. Where each leads${knows ? ", and until when it is yours" : ", and what uses it"}.`
          : "The names under which your sites and your mail are found."}
      </PageHead>
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {item && !waits && (
        <Notice tone="warning">There is no {item} here, or it was removed.</Notice>
      )}
      {!servers && (
        <Notice tone="info">
          {staff ? (
            <>
              There are no name servers yet. Give this installation's name servers their names in
              the{" "}
              <Link to="/console/settings" className={plain}>
                settings
              </Link>
              , under Server identity. Then domains can have their DNS here.
            </>
          ) : (
            "Your host has no name servers, so the DNS of your domains stays where it is."
          )}
        </Notice>
      )}
      {rows.length === 0 && servers && (
        <EmptyState icon={<Network size={28} />} title="No domains yet">
          One that you have goes on as it is: we look for what is in its DNS, and take it along.
        </EmptyState>
      )}
      {canManage && <WaitForThem projectId={projectId} rows={rows} />}
      {rows.length > 0 && (
        <DomainList projectId={projectId} rows={rows} contracts={contracts} knows={knows} />
      )}
      <Several
        staff={staff}
        zones={canManage ? data.zones.length : 0}
        own={canPay && !staff ? (own.data?.domains.length ?? 0) : 0}
        others={staff ? 0 : others}
      />
      {servers && canManage && (
        <RemovedLately
          removed={data.removed.map((z) => ({
            ...z,
            had: z.records === 1 ? "1 record" : `${z.records} records`,
          }))}
          onPutBack={async (zoneId) => {
            const res = await createClient(ZoneService, transport).putZoneBack({ zoneId });
            await refetch();
            if (res.zone) open(res.zone.name);
          }}
        />
      )}
      <AddWindow add={adding} onClose={() => setAdding(undefined)} />
    </>
  );
}

const number = (n: number) => capital(inWords(n));

/** The ways to change several of them in one go, and to those that lead to other projects. */
function Several({
  staff,
  zones,
  own,
  others,
}: {
  staff: boolean;
  zones: number;
  own: number;
  others: number;
}) {
  if (zones < 2 && own < 2 && others === 0) return null;
  return (
    <div className="flex flex-col gap-1.5 text-sm text-fg-muted">
      {zones > 1 && (
        <p>
          Do all of them need the same record?{" "}
          <Link to={staff ? "/console/domains" : "/panel/dns"} className={plain}>
            Change it in several at once
          </Link>
        </p>
      )}
      {(own > 1 || others > 0) && (
        <p>
          {others > 0 &&
            `${number(others)} more ${others === 1 ? "domain of yours leads" : "of your domains lead"} to other projects. `}
          <Link to="/panel/domains" className={plain}>
            {own > 1
              ? "All that you registered, and changes to several"
              : "All that you registered"}
          </Link>
        </p>
      )}
    </div>
  );
}
