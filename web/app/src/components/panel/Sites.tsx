// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  type Domain,
  type DomainCheck,
  type DomainProof,
  type PhpVersion,
  type Site,
  SiteKind,
  SiteService,
} from "@innkeeper/api";
import { Badge, Button, Card, Checkbox, EmptyState, Field, Notice } from "@innkeeper/ui";
import { Globe, Plus } from "lucide-react";
import { type FormEvent, useState } from "react";
import { type Backend, routeBackendText, siteBackendText } from "../../lib/backends.ts";
import { describeInstallation } from "../../lib/catalogue.ts";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";
import {
  checkPathPrefix,
  checkSiteName,
  describeSiteState,
  kindLabel,
  siteRefreshInterval,
} from "../../lib/sites.ts";
import { ClosedSiteActions, OpenClosedSite } from "./ClosedSite.tsx";
import { DomainRefused } from "./DomainRefused.tsx";
import { InstallationProgress } from "./InstallationProgress.tsx";
import { PageCache } from "./PageCache.tsx";
import { SectionLink } from "./ProjectNav.tsx";
import { RemovedLately } from "./RemovedLately.tsx";
import { ShowDomain } from "./ShowDomain.tsx";
import { SiteLogs } from "./SiteLogs.tsx";
import { SiteRulesPage } from "./SiteRules.tsx";
import {
  AppSelect,
  chosenBackend,
  defaultPhpVersion,
  type KindChoice,
  KindControl,
  PhpVersionSelect,
  type SiteStack,
  SiteStackForm,
  siteKind,
  useBackends,
  usePhpVersions,
  usualFolder,
} from "./SiteStack.tsx";
import { WordPressCard } from "./WordPressCard.tsx";

/** A project's sites: their domains, the DNS records to add, and forms to change them. */
export function Sites({ projectId, canManage }: { projectId: string; canManage: boolean }) {
  const { data, error, isPending, refetch } = useQuery(
    SiteService.method.listSites,
    { projectId },
    { refetchInterval: (query) => siteRefreshInterval(query.state.data?.sites ?? []) },
  );
  const sites = data?.sites ?? [];
  const versions = usePhpVersions();
  const apps = useBackends(projectId);
  // The site whose rules are open.
  const [opened, setOpened] = useState<string>();
  const site = sites.find((s) => s.id === opened);
  const transport = useTransport();
  // What did not come back with a site that was put back.
  const [leftOut, setLeftOut] = useState<string[]>([]);
  if (site) {
    return (
      <SiteRulesPage
        key={site.id}
        site={site}
        canManage={canManage}
        onBack={() => setOpened(undefined)}
      />
    );
  }
  return (
    <Card title="Sites">
      <div className="flex flex-col gap-4">
        {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
        {isPending && <p className="text-fg-muted">Loading…</p>}
        {data && sites.length === 0 && (
          <EmptyState icon={<Globe size={28} />} title="No sites yet">
            A site serves files, PHP or one of the project's apps over HTTPS, on its domains. Apps
            from the catalogue make their own.
          </EmptyState>
        )}
        {sites.length > 0 && (
          <ul aria-label="Sites" className="divide-y divide-line">
            {sites.map((s) => (
              <SiteItem
                key={s.id}
                site={s}
                canManage={canManage}
                versions={versions}
                apps={apps}
                onChange={refetch}
                onRules={() => setOpened(s.id)}
              />
            ))}
          </ul>
        )}
        {canManage && (
          <NewSite projectId={projectId} versions={versions} apps={apps} onCreated={refetch} />
        )}
        {leftOut.length > 0 && (
          <Notice tone="warning">The site is back, but not all of it. {leftOut.join(" ")}</Notice>
        )}
        {canManage && data && (
          <RemovedLately
            removed={data.removed.map((s) => ({
              ...s,
              had: s.domains.length > 0 ? s.domains.join(", ") : "no domain",
            }))}
            onPutBack={async (siteId) => {
              setLeftOut([]);
              const res = await createClient(SiteService, transport).putSiteBack({ siteId });
              setLeftOut(res.leftOut);
              await refetch();
            }}
          />
        )}
      </div>
    </Card>
  );
}

function SiteItem({
  site,
  canManage,
  versions,
  apps,
  onChange,
  onRules,
}: {
  site: Site;
  canManage: boolean;
  versions: PhpVersion[];
  apps: Backend[];
  onChange: () => Promise<unknown>;
  onRules: () => void;
}) {
  const [changing, setChanging] = useState(false);
  const [showLogs, setShowLogs] = useState(false);
  const transport = useTransport();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const [checks, setChecks] = useState<Record<string, DomainCheck>>();
  const { label, tone, detail } = describeSiteState(site);
  const installation = site.installation && describeInstallation(site.installation);
  // Closed to visitors, and there is something to see.
  const opens = site.locked && !installation && canManage;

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

  /** Runs a change and refreshes the list; false if it failed, with the error shown. */
  async function run(action: () => Promise<unknown>): Promise<boolean> {
    setBusy(true);
    setError(undefined);
    try {
      await action();
      await onChange();
      return true;
    } catch (e) {
      setError(errorMessage(e));
      return false;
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
          <Badge tone="neutral">{kindLabel(site)}</Badge>
          {installation && <Badge tone={installation.tone}>{installation.label}</Badge>}
          {site.locked && !installation && <Badge tone="warning">Closed to visitors</Badge>}
        </div>
        <div className="flex flex-wrap gap-2">
          {site.kind === SiteKind.PHP && (
            <Button
              aria-label={`Logs of ${site.name}`}
              aria-expanded={showLogs}
              onClick={() => setShowLogs(!showLogs)}
            >
              Logs
            </Button>
          )}
          {!installation && (
            <Button aria-label={`Rules of ${site.name}`} onClick={onRules}>
              Rules
            </Button>
          )}
          {canManage && !changing && !installation && (
            <Button
              aria-label={`Change what ${site.name} runs`}
              disabled={busy}
              onClick={() => setChanging(true)}
            >
              Change
            </Button>
          )}
          {canManage && !site.locked && !installation && (
            <Button
              aria-label={`Close to visitors: ${site.name}`}
              disabled={busy}
              onClick={() => void run(() => sites.setSiteLock({ siteId: site.id, locked: true }))}
            >
              Close to visitors
            </Button>
          )}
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
      </div>
      <InstallationProgress site={site} canManage={canManage} onChange={onChange} />
      {site.locked && !installation && (
        <div className="flex flex-col gap-3 rounded-lg border border-line p-3 text-sm">
          <p>
            Visitors see that the site is being set up.
            {canManage &&
              " You see the site itself once you open it here. If its app is new, make your account in it before you open it to everyone."}
          </p>
          {canManage && (
            <ClosedSiteActions site={site} label="Open in this browser" onChange={onChange} />
          )}
        </div>
      )}
      {site.kind === SiteKind.PHP && !installation && (
        <WordPressCard site={site} canManage={canManage} />
      )}
      {showLogs && <SiteLogs site={site} />}
      {changing && (
        <SiteStackForm
          site={site}
          versions={versions}
          apps={apps}
          busy={busy}
          onCancel={() => setChanging(false)}
          onSave={async (stack: SiteStack) => {
            if (await run(() => sites.updateSite({ id: site.id, ...stack }))) setChanging(false);
          }}
        />
      )}
      <p className="text-xs text-fg-muted">
        {site.kind === SiteKind.APP ? (
          <>
            {detail} Its requests go to {siteBackendText(site)}.
          </>
        ) : (
          <>
            {detail} Files: <span className="font-mono">{site.documentRoot}</span>
          </>
        )}
      </p>
      <PathRoutes site={site} apps={apps} canManage={canManage} busy={busy} run={run} />
      {(site.kind === SiteKind.PHP || site.kind === SiteKind.APP) && !installation && (
        <PageCache site={site} canManage={canManage} busy={busy} run={run} />
      )}
      {site.previewDomain && opens && site.domains.length > 0 && (
        <div className="flex flex-wrap items-center gap-2 text-sm">
          <span className="break-all">Preview: {site.previewDomain}</span>
          <OpenClosedSite site={site} domain={site.previewDomain} label="Open the preview" />
        </div>
      )}
      {site.previewDomain && !site.locked && (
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
                {d.proof
                  ? "Not shown to be yours yet"
                  : d.certificateNotAfter
                    ? `Certificate until ${formatTime(d.certificateNotAfter)}${d.certificateIssuer ? `, issued by ${d.certificateIssuer}` : ""}`
                    : missingCertificate(d)}
              </span>
              {d.zone && <ZoneOf projectId={site.projectId} domain={d} />}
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
          <Button busy={busy} onClick={() => void checkDns()}>
            Check DNS
          </Button>
        </div>
      )}
      {canManage && <AddDomain site={site} onAdded={onChange} />}
      {error && <Notice tone="danger">{error}</Notice>}
    </li>
  );
}

/**
 * A site's path routes: path prefixes that go to the project's apps, before
 * the site's own files or app (ADR-0025, decision 4).
 */
function PathRoutes({
  site,
  apps,
  canManage,
  busy,
  run,
}: {
  site: Site;
  apps: Backend[];
  canManage: boolean;
  busy: boolean;
  run: (action: () => Promise<unknown>) => Promise<boolean>;
}) {
  const sites = createClient(SiteService, useTransport());
  const [prefix, setPrefix] = useState("");
  const [chosenApp, setApp] = useState("");
  const app = chosenBackend(apps, chosenApp);
  const [problem, setProblem] = useState<string>();
  const canAdd = canManage && apps.length > 0;
  if (site.pathRoutes.length === 0 && !canAdd) return null;

  async function add(event: FormEvent) {
    event.preventDefault();
    const wanted = prefix.trim();
    const bad = checkPathPrefix(wanted);
    setProblem(bad);
    if (bad) return;
    if (await run(() => sites.addPathRoute({ siteId: site.id, prefix: wanted, ...app?.ref }))) {
      setPrefix("");
    }
  }

  return (
    <div className="flex flex-col gap-2">
      {site.pathRoutes.length > 0 && (
        <ul aria-label={`Path routes of ${site.name}`} className="flex flex-col gap-1 text-sm">
          {site.pathRoutes.map((r) => (
            <li key={r.prefix} className="flex flex-wrap items-center gap-2">
              <span className="font-mono text-xs break-all">{r.prefix}</span>
              <span className="text-xs text-fg-muted">goes to {routeBackendText(r)}</span>
              {canManage && (
                <Button
                  aria-label={`Remove the path route ${r.prefix}`}
                  disabled={busy}
                  onClick={() =>
                    void run(() => sites.removePathRoute({ siteId: site.id, prefix: r.prefix }))
                  }
                >
                  Remove
                </Button>
              )}
            </li>
          ))}
        </ul>
      )}
      {canAdd && (
        <form onSubmit={add} noValidate className="flex flex-wrap items-end gap-3">
          <Field
            label={`Send a path of ${site.name} to an app`}
            hint="Such as /api: it and the paths under it go to the app, as they are, before the site's own."
            value={prefix}
            onChange={(e) => setPrefix(e.target.value)}
            placeholder="/api"
            error={problem}
            autoComplete="off"
            autoCapitalize="none"
            spellCheck={false}
          />
          <AppSelect
            label={`App for the path of ${site.name}`}
            apps={apps}
            value={app?.key ?? ""}
            onChange={setApp}
          />
          <Button type="submit" busy={busy}>
            Add path route
          </Button>
        </form>
      )}
    </div>
  );
}

/** What somebody has to show for the domains of a site, once for each: www. goes with its domain. */
function toShow(domains: Domain[]): DomainProof[] {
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

/** A form that creates a site, with its first domain if given. */
function NewSite({
  projectId,
  versions,
  apps,
  onCreated,
}: {
  projectId: string;
  versions: PhpVersion[];
  apps: Backend[];
  onCreated: () => Promise<unknown>;
}) {
  const transport = useTransport();
  const [name, setName] = useState("");
  const [domain, setDomain] = useState("");
  const [www, setWww] = useState(true);
  const [kind, setKind] = useState<KindChoice>("static");
  const [chosenVersion, setVersion] = useState("");
  const version = chosenVersion || defaultPhpVersion(versions);
  const [chosenApp, setApp] = useState("");
  const app = chosenBackend(apps, chosenApp);
  const [folder, setFolder] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>();

  async function create(besideOthers: boolean) {
    const wanted = name.trim();
    const nameError = checkSiteName(wanted);
    if (nameError) {
      setError(new Error(nameError));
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
        kind: siteKind(kind),
        phpVersion: kind === "php" ? version : "",
        appProcessId: kind === "app" ? app?.ref.processId : undefined,
        appContainer: kind === "app" ? app?.ref.container : undefined,
        folder: kind === "app" ? "" : folder.trim(),
        besideOthers,
      });
      setName("");
      setDomain("");
      setFolder("");
      await onCreated();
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
        void create(false);
      }}
      noValidate
      aria-label="New site"
      className="flex flex-col gap-3 border-t border-line pt-4"
    >
      <h3 className="font-medium">New site</h3>
      <div className="grid gap-3 sm:grid-cols-2">
        <Field
          label="Site name"
          hint="3 to 32 lowercase letters, digits and hyphens."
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
      <KindControl
        name={`new-site-kind-${projectId}`}
        value={kind}
        onChange={setKind}
        withApps={apps.length > 0}
      />
      {kind === "php" && (
        <PhpVersionSelect versions={versions} value={version} onChange={setVersion} />
      )}
      {kind === "app" && <AppSelect apps={apps} value={app?.key ?? ""} onChange={setApp} />}
      {kind !== "app" && (
        <Field
          label="Folder"
          hint="Optional: where its files are in the project's home, such as public_html."
          value={folder}
          onChange={(e) => setFolder(e.target.value)}
          placeholder={usualFolder(name.trim() || "name")}
          autoComplete="off"
          autoCapitalize="none"
          spellCheck={false}
          maxLength={200}
        />
      )}
      <DomainRefused error={error} busy={busy} onAllow={() => void create(true)} />
      <div>
        <Button type="submit" variant="primary" busy={busy}>
          {!busy && <Plus aria-hidden size={16} />}
          Create site
        </Button>
      </div>
    </form>
  );
}
