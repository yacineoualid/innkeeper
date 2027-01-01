// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import {
  type Account,
  AccountState,
  BackupService,
  BringService,
  LimitKind,
  PlanService,
  type ProjectLimit,
} from "@innkeeper/api";
import { buttonClasses, Card, Meter, Nights, Notice, PageHead, Under } from "@innkeeper/ui";
import { ArrowLeftRight, Boxes, FolderOpen, PenLine, Plus } from "lucide-react";
import type { ReactNode } from "react";
import { isBringing, mayBring } from "../../../lib/bring.ts";
import { errorMessage } from "../../../lib/errors.ts";
import { inWords } from "../../../lib/format.ts";
import { howSites, lastBackup, nightsOf, whichNight } from "../../../lib/glance.ts";
import { describeDisk } from "../../../lib/hosting.ts";
import { greeting, useNeeds, waiting } from "../../../lib/needs.ts";
import { limitInfo, limitName } from "../../../lib/plans.ts";
import type { ProjectSection } from "../../../lib/projects.ts";
import { isStaff, useCurrentUser } from "../../../lib/session.ts";
import { BringNews } from "../BringNews.tsx";
import { SectionLink } from "../ProjectNav.tsx";
import { LatelyCard } from "./Lately.tsx";
import { SiteCards } from "./SiteCards.tsx";
import { useSites } from "./useSites.ts";

/** How a project is, for whoever has it: what needs them comes before this, on the same page. */
export function HomeHead({ project }: { project: Account }) {
  const me = useCurrentUser().data;
  const { sites } = useSites(project.id);
  const wait = waiting(useNeeds().data?.needs).length;
  const how = sites && howSites(sites.map((s) => s.is));
  const needs = wait > 0 && `${inWords(wait)} ${wait === 1 ? "thing needs" : "things need"} you.`;
  const place =
    project.state === AccountState.READY
      ? "Your place is ready."
      : "Your place is being made ready.";
  return (
    <PageHead
      title={
        sites?.length === 0
          ? greeting(me?.user?.name).replace(/^Good \w+/, "Welcome")
          : greeting(me?.user?.name)
      }
    >
      {[sites?.length === 0 ? place : how, needs].filter(Boolean).join(" ")}
    </PageHead>
  );
}

/** The first page of a project: its sites, what room there is, what is kept, and what happened. */
export function ProjectHome({ project, canManage }: { project: Account; canManage: boolean }) {
  const { list, sites } = useSites(project.id);
  return (
    <>
      {list.error && <Notice tone="danger">{errorMessage(list.error)}</Notice>}
      <BringNews project={project} />
      {sites?.length === 0 && <FirstDay project={project} canManage={canManage} />}
      {sites && sites.length > 0 && (
        <section aria-label="Your sites" className="flex flex-col gap-3">
          <div className="flex flex-wrap items-baseline justify-between gap-x-4">
            <h2 className="text-xl font-semibold">
              {sites.length === 1
                ? "Your site"
                : sites.length < 7
                  ? "Your sites"
                  : `Your ${inWords(sites.length).toLowerCase()} sites`}
            </h2>
            {sites.length >= 7 && (
              <span className="text-sm text-fg-muted">
                Page views in 24 hours, and over two weeks
              </span>
            )}
            {canManage && (
              <SectionLink
                projectId={project.id}
                section="new-site"
                className={`${buttonClasses({ variant: "ghost" })} text-primary-fg`}
              >
                <Plus aria-hidden size={16} />
                Add a site
              </SectionLink>
            )}
          </div>
          <Under>
            <SiteCards sites={sites} canManage={canManage} />
          </Under>
        </section>
      )}
      {list.isPending && <p className="text-fg-muted">Loading…</p>}
      <div className="grid grid-cols-[repeat(auto-fit,minmax(min(100%,17rem),1fr))] gap-4.5">
        <Room project={project} />
        <KeptSafe project={project} canManage={canManage} />
        <LatelyCard projectId={project.id} />
      </div>
    </>
  );
}

/** What most people look for: how much more there can be of it. */
const shown = [LimitKind.DISK_SPACE, LimitKind.MAILBOXES, LimitKind.SITES];

function Room({ project }: { project: Account }) {
  const { data, isPending } = useQuery(
    PlanService.method.readProjectLimits,
    { projectId: project.id },
    { retry: false },
  );
  const limits = shown
    .map((kind) => data?.limits?.limits.find((l) => l.kind === kind))
    .filter((l): l is ProjectLimit => l?.most !== undefined && l.most > 0n && l.used !== undefined);
  return (
    <Card title="Room in your plan" className="flex flex-col [&>div:last-child]:flex-1">
      <div className="flex h-full flex-col gap-4">
        {isPending && <p className="text-fg-muted">Loading…</p>}
        {!isPending && limits.length === 0 && <p>Space: {describeDisk(project)}</p>}
        {limits.map((l) => {
          const info = limitInfo(l.kind);
          const counted = l.kind !== LimitKind.DISK_SPACE;
          return (
            info && (
              <Meter
                key={l.kind}
                label={l.kind === LimitKind.DISK_SPACE ? "Space" : limitName(info)}
                value={Number(l.used)}
                max={Number(l.most)}
                format={(n) => info.text(BigInt(Math.round(n)))}
                // One of one site is no cause for alarm.
                warnAt={counted ? 1.01 : undefined}
                dangerAt={counted ? 1.01 : undefined}
              />
            )
          );
        })}
        <p className="mt-auto pt-1 font-medium">
          <SectionLink projectId={project.id} section="use">
            All about your plan and its use
          </SectionLink>
        </p>
      </div>
    </Card>
  );
}

function KeptSafe({ project, canManage }: { project: Account; canManage: boolean }) {
  const { data } = useQuery(
    BackupService.method.listBackups,
    { accountId: project.id },
    { retry: false },
  );
  const backups = data?.backups ?? [];
  const last = lastBackup(backups);
  const text = !data
    ? "Loading…"
    : last
      ? `A copy of everything, each night. The last one is from ${whichNight(last)}.`
      : !data.place
        ? "There is no place for copies yet. Your host sets that up."
        : data.nightly
          ? "From tonight on, there is a copy of everything each night."
          : "The copy of each night is off.";
  return (
    <Card title="Kept safe" className="flex flex-col [&>div:last-child]:flex-1">
      <div className="flex h-full flex-col gap-4">
        <p className="text-fg-muted">{text}</p>
        <Nights nights={nightsOf(backups)} />
        <p className="mt-auto flex">
          <SectionLink
            projectId={project.id}
            section="backups"
            className={`${buttonClasses()} flex-1`}
          >
            {last && canManage ? "Bring something back" : "All about it"}
          </SectionLink>
        </p>
      </div>
    </Card>
  );
}

/** Nothing is here yet: what one can put here, the most usual first. */
function FirstDay({ project, canManage }: { project: Account; canManage: boolean }) {
  const staff = isStaff(useCurrentUser().data);
  const { data: bringing } = useQuery(
    BringService.method.readBringing,
    { projectId: project.id },
    { enabled: mayBring(project), retry: false },
  );
  const mayComeHere =
    !!bringing && !isBringing(bringing) && !bringing.notPossible && bringing.inTheWay.length === 0;
  if (!canManage) {
    return (
      <Card title="Nothing is here yet">
        <p>There is no website in this project yet.</p>
      </Card>
    );
  }
  return (
    <section
      aria-label="Your first website"
      className="flex flex-wrap items-center gap-x-10 gap-y-6 rounded-xl border border-line bg-surface p-5 sm:p-8"
    >
      <span
        aria-hidden
        className="hidden h-44 w-34 shrink-0 rounded-t-full rounded-b-sm border-4 border-line-strong md:block"
      />
      <div className="flex min-w-0 flex-[1_1_24rem] flex-col gap-4">
        <div>
          <h2 className="text-2xl font-semibold">Put {staff ? "a" : "your"} first website here</h2>
          <p className="mt-1 text-fg-muted">
            It takes about a minute. If you have no domain yet, it gets an address to begin with.
          </p>
        </div>
        <ul className="grid gap-3 sm:grid-cols-2">
          <Way
            projectId={project.id}
            section="new-site"
            icon={<PenLine size={24} />}
            title="WordPress"
            first
          >
            You write and change it in the browser. Most people take this.
          </Way>
          {mayComeHere && !staff && (
            <Way
              projectId={project.id}
              section="bring"
              icon={<ArrowLeftRight size={24} />}
              title="I have a site elsewhere"
            >
              It comes here with its mail and its databases, and stays up meanwhile.
            </Way>
          )}
          <Way
            projectId={project.id}
            section="new-site"
            item="files"
            icon={<FolderOpen size={24} />}
            title="Files of my own"
          >
            Pages that you made yourself, or PHP.
          </Way>
          <Way
            projectId={project.id}
            section="new-site"
            item="other"
            icon={<Boxes size={24} />}
            title="Something else"
          >
            A blog with a newsletter, a counter of visitors, an app of your own.
          </Way>
        </ul>
      </div>
    </section>
  );
}

function Way({
  projectId,
  section,
  item,
  icon,
  title,
  first = false,
  children,
}: {
  projectId: string;
  section: ProjectSection;
  item?: string;
  icon: ReactNode;
  title: string;
  first?: boolean;
  children: ReactNode;
}) {
  return (
    <li className="flex">
      <SectionLink
        projectId={projectId}
        section={section}
        item={item}
        className={`flex flex-1 flex-col gap-1.5 rounded-lg border p-4 text-sm hover:border-line-strong focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-focus ${
          first ? "border-primary-fg bg-primary-soft" : "border-line bg-surface"
        }`}
      >
        <span aria-hidden className="text-primary-fg">
          {icon}
        </span>
        <span className="font-semibold">{title}</span>{" "}
        <span className="text-fg-muted">{children}</span>
      </SectionLink>
    </li>
  );
}
