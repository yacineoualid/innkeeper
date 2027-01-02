// SPDX-License-Identifier: AGPL-3.0-only

import { timestampDate } from "@bufbuild/protobuf/wkt";
import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  BackupService,
  LatelyService,
  MonitorService,
  type Site,
  SiteFilterMode,
  SiteKind,
  SiteService,
  type SiteTraffic,
  WordPressService,
} from "@innkeeper/api";
import {
  Badge,
  Bars,
  Button,
  buttonClasses,
  Card,
  Dialog,
  DialogClose,
  Notice,
  needButton,
  PageHead,
  SegmentedControl,
  Setting,
  Settings,
  Switch,
  settingClasses,
  tileClasses,
} from "@innkeeper/ui";
import { keepPreviousData } from "@tanstack/react-query";
import { Link, useLocation, useNavigate } from "@tanstack/react-router";
import { Database, FolderOpen, Mail, PackageOpen, ScrollText, UserPlus } from "lucide-react";
import { lazy, type ReactNode, Suspense, useState } from "react";
import { comesByItself } from "../../../lib/adding.ts";
import { siteBackendText } from "../../../lib/backends.ts";
import { errorMessage } from "../../../lib/errors.ts";
import {
  addressOf,
  clockTime,
  compareViews,
  lastBackup,
  runsOn,
  type SiteStatus,
  type SpanName,
  sinceWhen,
  spans,
  thatNight,
  viewBars,
  whichNight,
} from "../../../lib/glance.ts";
import { formatMilliseconds, milliseconds } from "../../../lib/monitor.ts";
import {
  type ProjectSection,
  projectPath,
  type SitePart,
  sectionParams,
  siteParams,
  siteParts,
} from "../../../lib/projects.ts";
import { cacheTime, serverHasSite } from "../../../lib/sites.ts";
import type { Adding } from "../../../lib/windows.ts";
import { SiteSignIns } from "../../guard/SiteSignIns.tsx";
import { SiteRequests } from "../../monitor/SiteRequests.tsx";
import { SiteWatch } from "../../monitor/SiteWatch.tsx";
import { AddWindow } from "../add/AddWindow.tsx";
import { BeingMade, useAsking } from "../add/BeingMade.tsx";
import { BringFiles, useStillNew } from "../add/BringFiles.tsx";
import { LeadHere } from "../add/LeadHere.tsx";
import { ClosedSiteActions } from "../ClosedSite.tsx";
import { CopyBeingMade, CopyOf } from "../copies/CopyOf.tsx";
import { MakeCopy } from "../copies/MakeCopy.tsx";
import { PageCache } from "../PageCache.tsx";
import { PathRoutes } from "../PathRoutes.tsx";
import { SectionLink } from "../ProjectNav.tsx";
import { ShowDomain } from "../ShowDomain.tsx";
import { SiteAddress, toShow } from "../SiteAddress.tsx";
import { SiteLogs } from "../SiteLogs.tsx";
import { SiteRulesPart } from "../SiteRules.tsx";
import { type SiteStack, SiteStackForm, useBackends, usePhpVersions } from "../SiteStack.tsx";
import { WordPressCard } from "../WordPressCard.tsx";
import { GoBack } from "./GoBack.tsx";
import { EditInWordPress, IntoWordPressNotice, useIntoWordPress } from "./IntoWordPress.tsx";
import type { SiteAtAGlance } from "./SiteCards.tsx";
import { SitePicture } from "./SitePicture.tsx";
import { useSites } from "./useSites.ts";
import { useTrouble } from "./useTrouble.ts";

// Few sites have a copy: what it takes to look into one comes with its page.
const CopyChanges = lazy(() =>
  import("../copies/CopyChanges.tsx").then((m) => ({ default: m.CopyChanges })),
);
const UpdatesCare = lazy(() =>
  import("../copies/UpdatesCare.tsx").then((m) => ({ default: m.UpdatesCare })),
);
const KeptMail = lazy(() =>
  import("../copies/KeptMail.tsx").then((m) => ({ default: m.KeptMail })),
);

type Run = (action: () => Promise<unknown>) => Promise<boolean>;

/** A site's page, or one of its settings: name is the site's, and part the last part of the address. */
export function SitePage({
  projectId,
  name,
  part,
  canManage,
}: {
  projectId: string;
  name: string;
  part?: string;
  canManage: boolean;
}) {
  const { list, sites, traffic } = useSites(projectId);
  const found = sites?.find((s) => s.site.name === name);
  // Whoever has just made it stays with its door until they go on themselves.
  const justMade = useLocation({ select: (l) => l.state.justMade }) === name;
  if (list.error) return <Notice tone="danger">{errorMessage(list.error)}</Notice>;
  if (!sites) return <p className="text-fg-muted">Loading…</p>;
  if (!found) {
    return (
      <>
        <PageHead title={name} back={<ToSites projectId={projectId} />} />
        <Notice tone="warning">There is no site of this name here, or it was removed.</Notice>
      </>
    );
  }
  const props = {
    site: found.site,
    is: found.is,
    sites,
    traffic: traffic?.find((t) => t.siteId === found.site.id),
    canManage,
    onChange: list.refetch,
  };
  if (part) return <OnePart key={part} part={part} {...props} />;
  const { how } = found.is;
  if (found.site.copy && found.site.installation && how !== "off") return <NewCopy {...props} />;
  return (justMade || how === "making" || how === "not_made") && how !== "off" ? (
    <NewSite {...props} />
  ) : (
    <WholeSite {...props} />
  );
}

/** A copy of another site that is being made, or could not be. */
function NewCopy({ site, canManage, onChange }: SiteProps) {
  const { busy, error, run } = useRun(onChange);
  return (
    <>
      <p className="text-sm font-medium text-primary-fg">
        <ToSites projectId={site.projectId} />
      </p>
      {error && <Notice tone="danger">{error}</Notice>}
      <CopyBeingMade site={site} canManage={canManage} onChange={onChange}>
        {canManage && <RemoveSite site={site} busy={busy} run={run} />}
      </CopyBeingMade>
    </>
  );
}

/** A site that is being made, or was made just now. */
function NewSite({ site, canManage, onChange }: SiteProps) {
  const { busy, error, run } = useRun(onChange);
  return (
    <>
      <p className="text-sm font-medium text-primary-fg">
        <ToSites projectId={site.projectId} />
      </p>
      {error && <Notice tone="danger">{error}</Notice>}
      <BeingMade site={site} canManage={canManage} onChange={onChange}>
        {canManage && site.installation && (
          <div>
            <RemoveSite site={site} busy={busy} run={run} />
          </div>
        )}
      </BeingMade>
    </>
  );
}

interface SiteProps {
  site: Site;
  is: SiteStatus;
  /** All of the project. */
  sites: readonly SiteAtAGlance[];
  traffic?: SiteTraffic;
  canManage: boolean;
  onChange: () => Promise<unknown>;
}

const ToSites = ({ projectId }: { projectId: string }) => (
  <SectionLink projectId={projectId} section="sites">
    Your sites
  </SectionLink>
);

/** Runs a change and has the page read the site anew. The error is shown where it was made. */
function useRun(onChange: () => Promise<unknown>) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const run: Run = async (action) => {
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
  };
  return { busy, error, run };
}

const seen = (is: SiteStatus) => is.how === "up" || is.how === "ready" || is.how === "down";

function WholeSite({ site, is, sites, traffic, canManage, onChange }: SiteProps) {
  const into = useIntoWordPress(site);
  const address = addressOf(site);
  const { busy, error, run } = useRun(onChange);
  const wordpress = site.wordpress && canManage && !site.installation;
  const client = createClient(SiteService, useTransport());
  return (
    <>
      <PageHead
        title={site.name}
        back={<ToSites projectId={site.projectId} />}
        status={<Badge tone={is.tone}>{is.label}</Badge>}
        actions={
          <>
            {address && seen(is) && (
              <a
                href={`https://${address}/`}
                target="_blank"
                rel="noreferrer"
                className={buttonClasses()}
              >
                Open the site
              </a>
            )}
            {wordpress && (
              <EditInWordPress
                site={site}
                into={into}
                // While it does not work, neither does this, most of the time.
                variant={is.how === "down" ? "secondary" : "primary"}
              />
            )}
          </>
        }
      />
      <IntoWordPressNotice into={into} />
      {error && <Notice tone="danger">{error}</Notice>}
      {is.how === "down" && <Trouble site={site} canManage={canManage} />}
      {is.how === "faulty" && (
        <Notice tone={is.tone === "danger" ? "danger" : "warning"}>{is.detail}</Notice>
      )}
      <NotLedHere site={site} canManage={canManage} />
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
      {site.copy && <CopyOf site={site} canManage={canManage} onChange={onChange} />}
      {site.locked && !site.installation && !site.copy && (
        <Card title="Visitors see that the site is being set up">
          <div className="flex flex-col gap-3">
            {canManage && (
              <>
                <p>
                  You see the site itself once you open it here. If its app is new, make your
                  account in it before you open it to everyone.
                </p>
                <ClosedSiteActions site={site} label="Open in this browser" onChange={onChange} />
              </>
            )}
          </div>
        </Card>
      )}
      <div className="flex flex-wrap items-start gap-4.5">
        <div className="flex min-w-0 flex-[2_1_30rem] flex-col gap-4.5">
          {is.how === "down" && <WhatItSays site={site} />}
          <NothingInIt site={site} canManage={canManage} onChange={onChange} />
          {site.kind === SiteKind.PHP && !site.installation && is.how !== "off" && (
            <WordPressCard site={site} canManage={canManage} />
          )}
          {site.wordpress && !site.copy && !site.installation && is.how !== "off" && (
            <MakeCopy site={site} sites={sites} canManage={canManage} onChange={onChange} />
          )}
          {/* Nobody comes to a copy but those who made it. */}
          {!site.copy && <PageViews site={site} />}
        </div>
        <div className="flex min-w-0 flex-[1_1_17rem] flex-col gap-4.5">
          <Facts site={site} is={is} traffic={traffic} />
          {site.kind !== SiteKind.STATIC && !site.installation && !site.copy && (
            <FastPages site={site} canManage={canManage} busy={busy} run={run} />
          )}
          {!site.copy && <Safe site={site} canManage={canManage} />}
        </div>
      </div>
      <Also site={site} canManage={canManage} />
      <HowSetUp site={site} traffic={traffic} />
      {canManage && (
        <div className="flex flex-wrap gap-2.5">
          {!site.locked && !site.installation && !site.copy && (
            <Button
              disabled={busy}
              onClick={() => void run(() => client.setSiteLock({ siteId: site.id, locked: true }))}
            >
              Close it to visitors for a while
            </Button>
          )}
          <RemoveSite site={site} busy={busy} run={run} />
        </div>
      )}
    </>
  );
}

/** What to change where a domain is registered that never led here. */
function NotLedHere({ site, canManage }: Pick<SiteProps, "site" | "canManage">) {
  const primary = site.domains.find((d) => d.primary);
  const maybe = !!primary && !primary.certificateNotAfter && !comesByItself(primary);
  const asking = useAsking(site, canManage && maybe);
  const got = asking.data;
  if (!maybe || !got || got.leadsHere || got.host !== primary.name) return null;
  return (
    <LeadHere
      site={site}
      domain={primary}
      asked={got}
      at={new Date(asking.dataUpdatedAt)}
      busy={asking.isFetching}
      onLook={() => void asking.refetch()}
    />
  );
}

/** A site of files into which nobody has put any yet. */
function NothingInIt({
  site,
  canManage,
  onChange,
}: Pick<SiteProps, "site" | "canManage" | "onChange">) {
  const isNew = useStillNew(site, canManage);
  if (!isNew.data) return null;
  return (
    <Card title="Nothing is in it yet">
      <BringFiles
        site={site}
        onDone={async () => {
          await isNew.refetch();
          await onChange();
        }}
      />
    </Card>
  );
}

/** What is wrong with a site that does not work, on the lamp, with what was done shortly before. */
function Trouble({ site, canManage }: { site: Site; canManage: boolean }) {
  const { began, problem, seenAs, shortly, backups, good } = useTrouble(site);
  return (
    <section
      aria-label="Needs you"
      className="flex flex-wrap gap-x-8 gap-y-4 rounded-xl border border-transparent bg-lamp px-5 py-4 text-on-lamp"
    >
      <div className="min-w-0 flex-[1_1_24rem]">
        <h2 className="text-lg font-semibold">
          {seenAs ? "It answers with an error" : "It does not work"}
          {began ? ` since ${sinceWhen(began)}` : ""}
        </h2>
        <p className="mt-0.5 text-sm">
          {seenAs
            ? `Your visitors see “${seenAs}”. `
            : problem && `Its server asked for its first page, and ${problem}. `}
          {good &&
            `There is a good copy from ${thatNight(good)}. What came in since then, such as orders, would be gone.`}
        </p>
        {canManage && (
          <div className="mt-3.5 flex flex-wrap gap-2.5">
            {good && site.kind !== SiteKind.APP && (
              <GoBack site={site} backups={backups} first={good}>
                <button type="button" className={needButton}>
                  Go back to {thatNight(good)}
                </button>
              </GoBack>
            )}
            <Link
              to="/panel/help"
              className="inline-flex min-h-11 items-center rounded-md border border-on-lamp/40 px-4 py-2 text-sm font-semibold focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-on-lamp"
            >
              Ask for help
            </Link>
          </div>
        )}
      </div>
      {shortly.length > 0 && (
        <div className="min-w-0 flex-[0_1_20rem] text-sm">
          <h3 className="font-semibold">Shortly before</h3>
          <ul className="mt-1 flex flex-col gap-1">
            {shortly.map((h) => (
              <li key={h.id} className="flex gap-3.5">
                <time className="min-w-11 shrink-0 whitespace-nowrap tabular-nums">
                  {h.at && clockTime(timestampDate(h.at))}
                </time>
                <span className="[overflow-wrap:anywhere]">
                  {`${h.name || (h.actor ? "You" : "")} ${h.brief}`.trim()}
                </span>
              </li>
            ))}
          </ul>
        </div>
      )}
    </section>
  );
}

/** The last error of the site's own program, with the file that it comes from (ADR-0079). */
function WhatItSays({ site }: { site: Site }) {
  const { data } = useQuery(SiteService.method.explainSite, { siteId: site.id }, { retry: false });
  const { data: before } = useQuery(
    LatelyService.method.listLately,
    { accountId: site.projectId, until: data?.since, limit: 20 },
    { retry: false, enabled: !!data?.file },
  );
  if (!data?.says) return null;
  const file = data.file.split("/").at(-1);
  const by = before?.happenings.find((h) => h.paths.includes(data.file));
  return (
    <Card
      title="What it says"
      description={
        file && (
          <>
            It comes from <strong className="font-semibold text-fg">{file}</strong>
            {by?.at &&
              `, the file that ${by.name || "you"} changed at ${clockTime(timestampDate(by.at))}`}
            .
          </>
        )
      }
      actions={
        <Link to={projectPath} params={siteParams(site, "logs")} className={buttonClasses()}>
          Read the log
        </Link>
      }
    >
      <p className="rounded-md bg-track px-3.5 py-3 font-mono text-xs leading-5 [overflow-wrap:anywhere]">
        {data.says}
      </p>
      {file && (
        <p className="mt-3">
          <SectionLink projectId={site.projectId} section="files">
            Go to the files
          </SectionLink>
          : <span className="font-mono text-xs [overflow-wrap:anywhere]">{data.file}</span>, line{" "}
          {data.line}
        </p>
      )}
    </Card>
  );
}

/** How often somebody opened a page of it (ADR-0077). */
function PageViews({ site }: { site: Site }) {
  const [name, setName] = useState<SpanName>("days");
  const span = spans.find((s) => s.value === name) ?? spans[0];
  const { data, error } = useQuery(
    MonitorService.method.getPageViews,
    { siteId: site.id, span: span.span },
    { retry: false, placeholderData: keepPreviousData },
  );
  // While another span is on its way, the old one stays as it is.
  const shown = spans.find((s) => data && s.span === spanOf(data.steps.length)) ?? span;
  return (
    <Card
      title="Page views"
      actions={
        <SegmentedControl
          legend="How long back"
          hideLegend
          name={`views-${site.id}`}
          options={spans}
          value={name}
          onChange={setName}
        />
      }
    >
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {!data && !error && <p className="text-fg-muted">Loading…</p>}
      {data && (
        <div className="flex flex-col gap-4">
          <p>
            <span className="block text-3xl font-semibold tabular-nums">
              {data.total.toLocaleString()}
            </span>
            <span className="text-fg-muted">{compareViews(data, shown.said)}</span>
          </p>
          <Bars
            bars={viewBars(data, shown.value)}
            label={`Page views of ${site.name} in the last ${shown.said}`}
            head={[shown.unit, "Page views"]}
          />
          <p className="text-fg-muted">
            Counted by the server, without cookies and without a word about who came. Robots that
            say so are left out.{" "}
            <Link
              to={projectPath}
              params={siteParams(site, "requests")}
              className="underline underline-offset-4"
            >
              All requests, and how fast they were answered
            </Link>
          </p>
        </div>
      )}
    </Card>
  );
}

const spanOf = (steps: number) => spans[steps === 14 ? 0 : steps === 13 ? 1 : 2].span;

/** How it looks, and what one asks about it first. */
function Facts({ site, is, traffic }: Pick<SiteProps, "site" | "is" | "traffic">) {
  const main = site.domains.find((d) => d.primary);
  const certificate = main?.proof
    ? "once it is shown to be yours"
    : main?.certificateNotAfter
      ? "renews by itself"
      : main
        ? "once the domain leads here"
        : "for its first address";
  const took = milliseconds(traffic?.health?.took);
  return (
    <section
      aria-label="The site"
      className="overflow-hidden rounded-xl border border-line bg-surface"
    >
      <SitePicture site={site} is={is} />
      <dl className="grid grid-cols-[max-content_1fr] gap-x-4 gap-y-2.5 px-5 py-4 text-sm [&_dd]:text-end [&_dd]:font-medium [&_dd]:[overflow-wrap:anywhere] [&_dt]:text-fg-muted">
        <dt>Address</dt>
        <dd>{main?.name ?? site.previewDomain}</dd>
        <dt>Certificate</dt>
        <dd>{certificate}</dd>
        {traffic?.watched && (
          <>
            <dt>Answers in</dt>
            <dd className={is.how === "down" ? "text-danger-fg" : ""}>
              {is.how === "down"
                ? "an error"
                : took === undefined
                  ? "not asked yet"
                  : formatMilliseconds(took)}
            </dd>
          </>
        )}
        <dt>Runs on</dt>
        <dd>{runsOn(site)}</dd>
      </dl>
    </section>
  );
}

/** Whether visitors get a kept copy of each page (ADR-0032). How long, the page behind it says. */
function FastPages({
  site,
  canManage,
  busy,
  run,
}: {
  site: Site;
  canManage: boolean;
  busy: boolean;
  run: Run;
}) {
  const client = createClient(SiteService, useTransport());
  const [emptied, setEmptied] = useState(false);
  const on = site.cacheSeconds > 0;
  return (
    <section
      aria-label="Fast pages"
      className="flex flex-col gap-2 rounded-xl border border-line bg-surface p-5 text-sm"
    >
      <Switch
        label="Fast pages"
        hint={
          on
            ? `Visitors get a kept copy of each page, for ${cacheTime(site.cacheSeconds)}.`
            : "Visitors can get a kept copy of each page, which is much faster."
        }
        checked={on}
        disabled={!canManage || busy}
        onChange={(checked) => {
          setEmptied(false);
          void run(() => client.setSiteCache({ siteId: site.id, seconds: checked ? 600 : 0 }));
        }}
      />
      {canManage && (
        <p className="flex flex-wrap gap-x-4 gap-y-1">
          {on && (
            <button
              type="button"
              className="underline underline-offset-4 disabled:opacity-60"
              // The server knows of the cache once it has the site as it is now.
              disabled={busy || !serverHasSite(site)}
              onClick={async () => {
                setEmptied(false);
                setEmptied(await run(() => client.emptySiteCache({ siteId: site.id })));
              }}
            >
              Make new ones now
            </button>
          )}
          <Link
            to={projectPath}
            params={siteParams(site, "speed")}
            className="underline underline-offset-4"
          >
            How it works
          </Link>
        </p>
      )}
      {emptied && <Notice tone="success">Visitors get the pages as they are now.</Notice>}
    </section>
  );
}

function Safe({ site, canManage }: { site: Site; canManage: boolean }) {
  const { data } = useQuery(
    BackupService.method.listBackups,
    { accountId: site.projectId },
    { retry: false },
  );
  const last = lastBackup(data?.backups ?? []);
  const text = !data
    ? "Loading…"
    : last
      ? `The last copy is from ${whichNight(last)}.`
      : "There is no copy yet.";
  if (last && canManage && site.kind !== SiteKind.APP && !site.installation) {
    return (
      <Card title="Kept safe">
        <div className="flex flex-col gap-3.5">
          <p className="text-fg-muted">{text}</p>
          <GoBack site={site} backups={data?.backups ?? []} first={last}>
            <Button>Go back to an earlier day</Button>
          </GoBack>
        </div>
      </Card>
    );
  }
  return (
    <Card title="Kept safe">
      <p className="text-fg-muted">{text}</p>
      <p className="mt-3.5 flex">
        <SectionLink
          projectId={site.projectId}
          section="backups"
          className={`${buttonClasses()} flex-1`}
        >
          All about it
        </SectionLink>
      </p>
    </Card>
  );
}

/** What else one can do, as tiles. */
function Also({ site, canManage }: { site: Site; canManage: boolean }) {
  const [adding, setAdding] = useState<Adding>();
  const tile = (section: ProjectSection, icon: ReactNode, text: string) => (
    <li key={text} className="flex">
      <Link
        to={projectPath}
        params={sectionParams(site.projectId, section)}
        className={`${tileClasses} flex-1`}
      >
        {icon}
        {text}
      </Link>
    </li>
  );
  return (
    <section aria-label="What else you can do" className="flex flex-col gap-3">
      <h2 className="text-lg font-semibold">What else you can do</h2>
      <AddWindow add={adding} onClose={() => setAdding(undefined)} />
      <ul className="grid grid-cols-[repeat(auto-fit,minmax(min(100%,16rem),1fr))] gap-3">
        {tile("files", <FolderOpen aria-hidden size={20} />, "Open its files")}
        {site.kind !== SiteKind.STATIC &&
          tile("databases", <Database aria-hidden size={20} />, "Open its database")}
        {site.kind === SiteKind.PHP && (
          <li className="flex">
            <Link
              to={projectPath}
              params={siteParams(site, "logs")}
              className={`${tileClasses} flex-1`}
            >
              <ScrollText aria-hidden size={20} />
              Read its logs
            </Link>
          </li>
        )}
        {canManage && !site.copy && (
          <li className="flex">
            <button
              type="button"
              onClick={() =>
                setAdding({
                  what: "mailbox",
                  projectId: site.projectId,
                  domain: (site.domains.find((d) => d.primary) ?? site.domains[0])?.name,
                })
              }
              className={`${tileClasses} flex-1 text-start`}
            >
              <Mail aria-hidden size={20} />
              Add a mailbox for it
            </button>
          </li>
        )}
        {canManage && tile("files", <UserPlus aria-hidden size={20} />, "Let somebody help")}
        {canManage &&
          tile("backups", <PackageOpen aria-hidden size={20} />, "Take all of it along")}
      </ul>
    </section>
  );
}

const several = (n: number, one: string, more: string) => (n === 1 ? one : `${n} ${more}`);

/** How it is set up: each setting with what holds now, and a page of its own behind it. */
function HowSetUp({ site, traffic }: Pick<SiteProps, "site" | "traffic">) {
  const rules = useQuery(SiteService.method.getSiteRules, { siteId: site.id }, { retry: false })
    .data?.rules;
  const updates = site.wordpress && !site.copy && !site.installation;
  const care = useQuery(
    WordPressService.method.readWordPressTry,
    { siteId: site.id },
    { enabled: updates, retry: false },
  ).data?.care;
  const main = site.domains.find((d) => d.primary)?.name ?? site.previewDomain;
  const others = site.domains.filter((d) => !d.primary);
  const www = others.some((d) => d.name === `www.${main}`);
  const more = others.length - (www ? 1 : 0);
  const pages = [
    rules?.errorPages?.notFound,
    rules?.errorPages?.forbidden,
    rules?.errorPages?.broken,
  ].filter(Boolean).length;
  const now: Partial<Record<SitePart, ReactNode>> = {
    address: main
      ? `${main}${www ? ", and with www." : ""}${more > 0 ? `, and ${several(more, "one more", "more")}` : ""}`
      : "None yet",
    runs: runsOn(site),
  };
  if (!site.installation) {
    if (updates) {
      now.updates =
        care &&
        `${
          care.atNight
            ? "Tried at night on a copy, and made if nothing is worse"
            : "When you say so, tried on a copy first"
        }${care.closesHoles || care.closesEverywhere ? ". Known holes are closed within the hour" : ""}`;
    }
    now.visitors = site.locked
      ? "Nobody: it is closed"
      : rules &&
        (rules.access.length === 0
          ? "Everybody"
          : `Not everybody, everywhere: ${several(rules.access.length, "one rule", "rules")}`);
    now.redirects =
      rules &&
      (rules.redirects.length === 0
        ? "Nowhere: there are none"
        : several(rules.redirects.length, "One of them leads on", "of them lead on"));
    if (site.kind !== SiteKind.STATIC) {
      now.filter =
        rules &&
        (rules.filter?.mode === SiteFilterMode.REFUSE
          ? "On"
          : rules.filter?.mode === SiteFilterMode.TELL
            ? "It only tells of them"
            : "Off");
    }
    now.answers =
      rules &&
      (pages + rules.headers.length === 0
        ? "As the site has them"
        : [
            pages > 0 && several(pages, "one page", "pages"),
            rules.headers.length > 0 && several(rules.headers.length, "one header", "headers"),
          ]
            .filter(Boolean)
            .join(", and ")
            .replace(/^o/, "O"));
    now.apps =
      site.pathRoutes.length === 0 ? "None" : site.pathRoutes.map((r) => r.prefix).join(", ");
    now.care =
      traffic &&
      (traffic.watched
        ? "Its server asks it every five minutes, and an email comes if it does not work"
        : "Nobody asks whether it works");
  }
  return (
    <section aria-label="How it is set up" className="flex flex-col gap-3">
      <h2 className="text-lg font-semibold">How it is set up</h2>
      <Settings label="Settings">
        {siteParts
          .filter((p) => p.id in now)
          .map((p) => (
            <li key={p.id}>
              <Link to={projectPath} params={siteParams(site, p.id)} className={settingClasses}>
                <Setting name={p.label}>{now[p.id] ?? "…"}</Setting>
              </Link>
            </li>
          ))}
      </Settings>
    </section>
  );
}

function RemoveSite({ site, busy, run }: { site: Site; busy: boolean; run: Run }) {
  const client = createClient(SiteService, useTransport());
  const navigate = useNavigate();
  return (
    <Dialog
      title={`Remove ${site.name}?`}
      description={
        site.copy
          ? `It is the copy. ${site.copy.ofSiteName} stays as it is.`
          : "Visitors no longer get it from then on."
      }
      trigger={
        <Button variant="danger" busy={busy}>
          {site.copy ? "Remove the copy…" : "Remove the site…"}
        </Button>
      }
      footer={
        <>
          <DialogClose asChild>
            <Button>Cancel</Button>
          </DialogClose>
          <DialogClose asChild>
            <Button
              variant="danger"
              aria-label={`Remove ${site.name}`}
              onClick={async () => {
                // It is gone from the list then, and this page with it.
                if (await run(() => client.removeSite({ id: site.id }))) {
                  void navigate({
                    to: projectPath,
                    params: sectionParams(site.projectId, "sites"),
                    replace: true,
                  });
                }
              }}
            >
              Remove it
            </Button>
          </DialogClose>
        </>
      }
    >
      <p>
        {site.copy
          ? "Its files, its database and the mail that it kept go with it. What you have not brought to the live site is lost. You can make another copy at any time."
          : site.installation
            ? "What was made for it goes, too."
            : "Its files and its database stay where they are. For 30 days, you can put the site back as it was."}
      </p>
    </Dialog>
  );
}

/** One of a site's settings, on a page of its own. */
function OnePart({
  part,
  site,
  is,
  sites,
  traffic,
  canManage,
  onChange,
}: SiteProps & { part: string }) {
  const info = siteParts.find((p) => p.id === part);
  return (
    <>
      <PageHead
        title={info?.label ?? part}
        back={
          <Link to={projectPath} params={siteParams(site)}>
            {site.name}
          </Link>
        }
        status={
          is.how === "up" || is.how === "ready" ? undefined : (
            <Badge tone={is.tone}>{is.label}</Badge>
          )
        }
      />
      {info ? (
        <Part id={info.id} {...{ site, is, sites, traffic, canManage, onChange }} />
      ) : (
        <Notice tone="warning">There is no such page about a site.</Notice>
      )}
    </>
  );
}

function Part({ id, site, traffic, canManage, onChange }: SiteProps & { id: SitePart }) {
  const { busy, error, run } = useRun(onChange);
  const apps = useBackends(site.projectId);
  const props = { site, canManage, busy, run };
  const page = (() => {
    switch (id) {
      case "address":
        return <SiteAddress {...props} onChange={onChange} />;
      case "runs":
        return <Runs {...props} />;
      case "visitors":
      case "redirects":
      case "filter":
      case "answers":
        return <SiteRulesPart site={site} of={id} canManage={canManage} />;
      case "apps":
        return <PathRoutes {...props} apps={apps} />;
      case "updates":
        return (
          <Suspense fallback={<p className="text-fg-muted">Loading…</p>}>
            <UpdatesCare site={site} canManage={canManage} />
          </Suspense>
        );
      case "care":
        return traffic ? (
          <Card title="Whether it works">
            <div className="flex flex-col gap-6">
              <SiteWatch site={traffic} canManage={canManage} />
              <SiteSignIns siteId={site.id} canManage={canManage} />
            </div>
          </Card>
        ) : (
          <p className="text-fg-muted">Loading…</p>
        );
      case "speed":
        return (
          <Card title={`Copies of its pages`}>
            <PageCache {...props} />
          </Card>
        );
      case "requests":
        return <SiteRequests projectId={site.projectId} siteId={site.id} />;
      case "changes":
        return (
          <Suspense fallback={<p className="text-fg-muted">Loading…</p>}>
            <CopyChanges site={site} canManage={canManage} />
          </Suspense>
        );
      case "kept-mail":
        return (
          <Suspense fallback={<p className="text-fg-muted">Loading…</p>}>
            <KeptMail site={site} />
          </Suspense>
        );
      case "logs":
        return site.kind === SiteKind.PHP ? (
          <SiteLogs site={site} />
        ) : (
          <Notice tone="info">
            {site.kind === SiteKind.APP
              ? "Its app has the logs, under Apps."
              : "The edge serves its files, and writes no log of its own."}
          </Notice>
        );
    }
  })();
  return (
    <>
      {error && <Notice tone="danger">{error}</Notice>}
      {page}
    </>
  );
}

/** What a site runs, and where its files are. */
function Runs({
  site,
  canManage,
  busy,
  run,
}: {
  site: Site;
  canManage: boolean;
  busy: boolean;
  run: Run;
}) {
  const client = createClient(SiteService, useTransport());
  const versions = usePhpVersions();
  const apps = useBackends(site.projectId);
  const navigate = useNavigate();
  const back = () => void navigate({ to: projectPath, params: siteParams(site) });
  return (
    <Card title={runsOn(site)}>
      <div className="flex flex-col gap-4">
        <p>
          {site.kind === SiteKind.APP ? (
            <>Its requests go to {siteBackendText(site)}.</>
          ) : (
            <>
              Files:{" "}
              <span className="font-mono text-xs [overflow-wrap:anywhere]">
                {site.documentRoot}
              </span>
            </>
          )}
        </p>
        {canManage && !site.installation && versions.length === 0 && (
          <p className="text-fg-muted">Loading…</p>
        )}
        {canManage && !site.installation && versions.length > 0 && (
          <SiteStackForm
            // Again with what holds now, once the list has it.
            key={`${site.kind} ${site.phpVersion} ${site.folder}`}
            site={site}
            versions={versions}
            apps={apps}
            busy={busy}
            onCancel={back}
            onSave={async (stack: SiteStack) => {
              if (await run(() => client.updateSite({ id: site.id, ...stack }))) back();
            }}
          />
        )}
      </div>
    </Card>
  );
}
