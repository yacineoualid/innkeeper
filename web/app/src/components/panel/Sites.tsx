// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { type DomainCheck, type Site, SiteService } from "@innkeeper/api";
import { Badge, Button, Card, Checkbox, EmptyState, Field, Notice } from "@innkeeper/ui";
import { Globe, Plus } from "lucide-react";
import { type FormEvent, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";
import { checkSiteName, describeSiteState, siteRefreshInterval } from "../../lib/sites.ts";

/** A project's sites: their domains, the DNS records to add, and forms to change them. */
export function Sites({ projectId, canManage }: { projectId: string; canManage: boolean }) {
  const { data, error, isPending, refetch } = useQuery(
    SiteService.method.listSites,
    { projectId },
    { refetchInterval: (query) => siteRefreshInterval(query.state.data?.sites ?? []) },
  );
  const sites = data?.sites ?? [];
  return (
    <Card title="Sites and apps">
      <div className="flex flex-col gap-4">
        {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
        {isPending && <p className="text-fg-muted">Loading…</p>}
        {data && sites.length === 0 && (
          <EmptyState icon={<Globe size={28} />} title="No sites yet">
            A static site comes first: files in the project's home, served over HTTPS on its
            domains. PHP sites, apps, databases and containers follow.
          </EmptyState>
        )}
        {sites.length > 0 && (
          <ul aria-label="Sites" className="divide-y divide-line">
            {sites.map((s) => (
              <SiteItem key={s.id} site={s} canManage={canManage} onChange={refetch} />
            ))}
          </ul>
        )}
        {canManage && <NewSite projectId={projectId} onCreated={refetch} />}
      </div>
    </Card>
  );
}

function SiteItem({
  site,
  canManage,
  onChange,
}: {
  site: Site;
  canManage: boolean;
  onChange: () => Promise<unknown>;
}) {
  const transport = useTransport();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const [checks, setChecks] = useState<Record<string, DomainCheck>>();
  const { label, tone, detail } = describeSiteState(site);

  async function checkDns() {
    setBusy(true);
    setError(undefined);
    try {
      const res = await sites.checkDomains({ siteId: site.id });
      setChecks(Object.fromEntries(res.checks.map((c) => [c.name, c])));
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  async function run(action: () => Promise<unknown>) {
    setBusy(true);
    setError(undefined);
    try {
      await action();
      await onChange();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }
  const sites = createClient(SiteService, transport);

  return (
    <li className="flex flex-col gap-3 py-4">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex flex-wrap items-center gap-2">
          <h3 className="font-medium">{site.name}</h3>
          <Badge tone={tone}>{label}</Badge>
        </div>
        {canManage && (
          <Button
            variant="danger"
            busy={busy}
            aria-label={`Remove ${site.name}`}
            onClick={() => void run(() => sites.removeSite({ id: site.id }))}
          >
            Remove
          </Button>
        )}
      </div>
      <p className="text-xs text-fg-muted">
        {detail} Files: <span className="font-mono">{site.documentRoot}</span>
      </p>
      {site.previewDomain && (
        <p className="text-sm">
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
      {site.domains.length > 0 ? (
        <ul aria-label={`Domains of ${site.name}`} className="flex flex-col gap-1 text-sm">
          {site.domains.map((d) => (
            <li key={d.name} className="flex flex-wrap items-center gap-2">
              <span className="break-all">{d.name}</span>
              {d.primary && <Badge tone="info">Primary</Badge>}
              {d.redirectTo && (
                <span className="text-xs text-fg-muted">redirects to {d.redirectTo}</span>
              )}
              <span className="text-xs text-fg-muted">
                {d.certificateNotAfter
                  ? `Certificate until ${formatTime(d.certificateNotAfter)}${d.certificateIssuer ? `, issued by ${d.certificateIssuer}` : ""}`
                  : "No certificate yet"}
              </span>
              <DnsResult check={checks?.[d.name]} />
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
          <Button busy={busy} onClick={() => void checkDns()}>
            Check DNS
          </Button>
        </div>
      )}
      {canManage && (
        <AddDomain
          siteName={site.name}
          onAdd={(domain, addWww) =>
            run(() => sites.addDomain({ siteId: site.id, domain, addWww }))
          }
          busy={busy}
        />
      )}
      {error && <Notice tone="danger">{error}</Notice>}
    </li>
  );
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

function AddDomain({
  siteName,
  onAdd,
  busy,
}: {
  siteName: string;
  onAdd: (domain: string, addWww: boolean) => Promise<void>;
  busy: boolean;
}) {
  const [domain, setDomain] = useState("");
  const [www, setWww] = useState(true);
  async function submit(event: FormEvent) {
    event.preventDefault();
    await onAdd(domain.trim(), www);
    setDomain("");
  }
  return (
    <form onSubmit={submit} noValidate className="flex flex-wrap items-end gap-3">
      <Field
        label={`Add a domain to ${siteName}`}
        value={domain}
        onChange={(e) => setDomain(e.target.value)}
        placeholder="example.com"
        autoComplete="off"
        autoCapitalize="none"
        spellCheck={false}
      />
      <Checkbox label="Also www." checked={www} onChange={(e) => setWww(e.target.checked)} />
      <Button type="submit" busy={busy}>
        Add domain
      </Button>
    </form>
  );
}

/** A form that creates a site, with its first domain if given. */
function NewSite({
  projectId,
  onCreated,
}: {
  projectId: string;
  onCreated: () => Promise<unknown>;
}) {
  const transport = useTransport();
  const [name, setName] = useState("");
  const [domain, setDomain] = useState("");
  const [www, setWww] = useState(true);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();

  async function create(event: FormEvent) {
    event.preventDefault();
    const wanted = name.trim();
    const nameError = checkSiteName(wanted);
    if (nameError) {
      setError(nameError);
      return;
    }
    setBusy(true);
    setError(undefined);
    try {
      await createClient(SiteService, transport).createSite({
        projectId,
        name: wanted,
        domain: domain.trim(),
        addWww: domain.trim() !== "" && www,
      });
      setName("");
      setDomain("");
      await onCreated();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <form
      onSubmit={create}
      noValidate
      aria-label="New site"
      className="flex flex-col gap-3 border-t border-line pt-4"
    >
      <h3 className="font-medium">New site</h3>
      <div className="grid gap-3 sm:grid-cols-2">
        <Field
          label="Site name"
          hint="3 to 32 lowercase letters, digits and hyphens. Its files go in sites/<name>/public in the project's home."
          value={name}
          onChange={(e) => setName(e.target.value)}
          autoComplete="off"
          autoCapitalize="none"
          spellCheck={false}
          maxLength={32}
        />
        <Field
          label="Domain"
          hint="Optional: you can add domains later."
          value={domain}
          onChange={(e) => setDomain(e.target.value)}
          placeholder="example.com"
          autoComplete="off"
          autoCapitalize="none"
          spellCheck={false}
        />
      </div>
      <Checkbox
        label="Also www., redirecting to the domain"
        checked={www}
        onChange={(e) => setWww(e.target.checked)}
      />
      {error && <Notice tone="danger">{error}</Notice>}
      <div>
        <Button type="submit" variant="primary" busy={busy}>
          {!busy && <Plus aria-hidden size={16} />}
          Create site
        </Button>
      </div>
    </form>
  );
}
