// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import {
  type Domain,
  type DomainCheck,
  type DomainProof,
  type Site,
  SiteService,
} from "@innkeeper/api";
import { Badge, Button, Card, Checkbox, Field, Notice } from "@innkeeper/ui";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";
import { OpenClosedSite } from "./ClosedSite.tsx";
import { DomainRefused } from "./DomainRefused.tsx";
import { SectionLink } from "./ProjectNav.tsx";
import { ShowDomain } from "./ShowDomain.tsx";

/** Where people find a site: its domains, what the DNS has to say, and the address that it had first. */
export function SiteAddress({
  site,
  canManage,
  busy,
  run,
  onChange,
}: {
  site: Site;
  canManage: boolean;
  busy: boolean;
  run: (action: () => Promise<unknown>) => Promise<boolean>;
  onChange: () => Promise<unknown>;
}) {
  const sites = createClient(SiteService, useTransport());
  const [checks, setChecks] = useState<Record<string, DomainCheck>>();
  const [checking, setChecking] = useState(false);
  const [error, setError] = useState<string>();

  async function checkDns() {
    setChecking(true);
    setError(undefined);
    try {
      const res = await sites.checkDomains({ siteId: site.id });
      setChecks(Object.fromEntries(res.checks.map((c) => [c.name, c])));
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setChecking(false);
    }
  }

  return (
    <Card title="Domains">
      <div className="flex flex-col gap-4">
        {site.domains.length > 0 ? (
          <ul aria-label={`Domains of ${site.name}`} className="flex flex-col gap-1 text-sm">
            {site.domains.map((d) => (
              <li key={d.name} className="flex flex-wrap items-center gap-2">
                <span className="break-all">{d.name}</span>{" "}
                {d.primary && <Badge tone="info">Primary</Badge>}{" "}
                {d.redirectTo && (
                  <span className="text-xs text-fg-muted">redirects to {d.redirectTo}</span>
                )}{" "}
                <span className="text-xs text-fg-muted">
                  {d.proof
                    ? "Not shown to be yours yet"
                    : d.certificateNotAfter
                      ? `Certificate until ${formatTime(d.certificateNotAfter)}${d.certificateIssuer ? `, issued by ${d.certificateIssuer}` : ""}`
                      : missingCertificate(d)}
                </span>{" "}
                {d.zone && <ZoneOf projectId={site.projectId} domain={d} />}{" "}
                <DnsResult check={checks?.[d.name]} />{" "}
                {canManage && (
                  <Button
                    aria-label={`Remove ${d.name}`}
                    disabled={busy}
                    onClick={() =>
                      void run(() => sites.removeDomain({ siteId: site.id, domain: d.name }))
                    }
                  >
                    Remove
                  </Button>
                )}
              </li>
            ))}
          </ul>
        ) : (
          <p className="text-sm text-fg-muted">No domain yet.</p>
        )}
        {toShow(site.domains).map((proof) => (
          <ShowDomain
            key={proof.domain}
            proof={proof}
            projectId={site.projectId}
            what="The site is not there until you show that it is yours"
            canManage={canManage}
            onChange={onChange}
          />
        ))}
        {site.dnsRecords.length > 0 && (
          <div className="relative overflow-x-auto">
            <table className="w-full text-start text-sm">
              <caption className="text-start text-xs text-fg-muted">
                Add these records at the domain's DNS provider, so the domains point at this server.
              </caption>
              <thead className="text-xs text-fg-muted">
                <tr>
                  <th scope="col" className="py-1 pe-4 font-medium">
                    Name
                  </th>
                  <th scope="col" className="py-1 pe-4 font-medium">
                    Type
                  </th>
                  <th scope="col" className="py-1 font-medium">
                    Value
                  </th>
                </tr>
              </thead>
              <tbody className="divide-y divide-line">
                {site.dnsRecords.map((r) => (
                  <tr key={`${r.name} ${r.type}`}>
                    <td className="py-1 pe-4 break-all">{r.name}</td>
                    <td className="py-1 pe-4">{r.type}</td>
                    <td className="py-1 font-mono text-xs">{r.value}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
        {site.domains.length > 0 && (
          <div>
            <Button busy={checking} onClick={() => void checkDns()}>
              Check DNS
            </Button>
          </div>
        )}
        {site.previewDomain && (
          <div className="flex flex-wrap items-center gap-2">
            {site.locked ? (
              <>
                <span className="break-all">Preview: {site.previewDomain}</span>
                {canManage && !site.installation && site.domains.length > 0 && (
                  <OpenClosedSite
                    site={site}
                    domain={site.previewDomain}
                    label="Open the preview"
                  />
                )}
              </>
            ) : (
              <p>
                Preview:{" "}
                <a
                  href={`https://${site.previewDomain}/`}
                  className="break-all underline underline-offset-4"
                  target="_blank"
                  rel="noreferrer"
                >
                  {site.previewDomain}
                </a>
              </p>
            )}
          </div>
        )}
        {canManage && <AddDomain site={site} onAdded={onChange} />}
        {error && <Notice tone="danger">{error}</Notice>}
      </div>
    </Card>
  );
}

/** What somebody has to show for the domains of a site, once for each: www. goes with its domain. */
export function toShow(domains: Domain[]): DomainProof[] {
  const all = new Map<string, DomainProof>();
  for (const { proof } of domains) if (proof) all.set(proof.domain, proof);
  return [...all.values()];
}

/** Where a domain points, from Check DNS. */
function DnsResult({ check }: { check: DomainCheck | undefined }) {
  if (!check) return null;
  if (check.pointsHere) return <Badge tone="success">Points here</Badge>;
  const detail = check.problem || `points at ${check.addresses.join(", ")}`;
  return (
    <span className="inline-flex flex-wrap items-center gap-2">
      <Badge tone="warning">Not pointing here</Badge>
      <span className="text-xs text-fg-muted">{detail}</span>
    </span>
  );
}

/** Why a domain has no certificate yet, where that is not only for want of a visitor. */
function missingCertificate(d: Domain): string {
  if (!d.name.startsWith("*.")) return "No certificate yet";
  return d.zoneUsed
    ? "Its certificate is on its way, which takes a minute or two"
    : `Its certificate comes once ${d.zone || "the domain"} leads here`;
}

/** That a domain's DNS is here, and what that means for the name. */
function ZoneOf({ projectId, domain: d }: { projectId: string; domain: Domain }) {
  const zone = (
    <SectionLink projectId={projectId} section="domains">
      {d.zone}
    </SectionLink>
  );
  return (
    <span className="text-xs text-fg-muted">
      {d.zoneRecords ? (
        <>Its DNS is here, in {zone}</>
      ) : (
        <>Its DNS is here: a record of {zone} says where it leads</>
      )}
      {!d.zoneUsed && `. ${d.zone} does not lead here yet`}
    </span>
  );
}

function AddDomain({ site, onAdded }: { site: Site; onAdded: () => Promise<unknown> }) {
  const transport = useTransport();
  const [domain, setDomain] = useState("");
  const [www, setWww] = useState(true);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>();
  // One for all names below a domain has www. among them.
  const below = domain.trim().startsWith("*");

  async function add(besideOthers: boolean) {
    setBusy(true);
    setError(undefined);
    try {
      await createClient(SiteService, transport).addDomain({
        siteId: site.id,
        domain: domain.trim(),
        addWww: www && !below,
        besideOthers,
      });
      setDomain("");
      await onAdded();
    } catch (e) {
      setError(e);
    } finally {
      setBusy(false);
    }
  }

  return (
    <form
      onSubmit={(event) => {
        event.preventDefault();
        void add(false);
      }}
      noValidate
      className="flex flex-col gap-3"
    >
      <div className="flex flex-wrap items-end gap-3">
        <Field
          label={`Add a domain to ${site.name}`}
          value={domain}
          onChange={(e) => setDomain(e.target.value)}
          placeholder="example.com"
          autoComplete="off"
          autoCapitalize="none"
          spellCheck={false}
        />
        <Checkbox
          label="Also www."
          checked={www && !below}
          disabled={below}
          onChange={(e) => setWww(e.target.checked)}
        />
        <Button type="submit" busy={busy}>
          Add domain
        </Button>
      </div>
      <DomainRefused error={error} busy={busy} onAllow={() => void add(true)} />
    </form>
  );
}
