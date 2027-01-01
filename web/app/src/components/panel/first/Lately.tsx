// SPDX-License-Identifier: AGPL-3.0-only

import { timestampDate } from "@bufbuild/protobuf/wkt";
import { createClient } from "@connectrpc/connect";
import { useInfiniteQuery, useQuery, useTransport } from "@connectrpc/connect-query";
import {
  type Happening,
  LatelyActor,
  LatelyKind,
  LatelyService,
  SiteService,
  WayBack,
} from "@innkeeper/api";
import {
  Button,
  buttonClasses,
  Card,
  initials,
  Notice,
  PageHead,
  SegmentedControl,
} from "@innkeeper/ui";
import { keepPreviousData } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { useState } from "react";
import { errorMessage } from "../../../lib/errors.ts";
import { formatDate } from "../../../lib/format.ts";
import { clockTime, dayHeading, lately } from "../../../lib/glance.ts";
import { projectPath, siteParams } from "../../../lib/projects.ts";
import { useCurrentUser } from "../../../lib/session.ts";
import { SectionLink } from "../ProjectNav.tsx";

/** Who did it, as the first word of the sentence. What happened by itself has none. */
export const whoDid = (h: Happening) => (h.actor === LatelyActor.YOU ? "You" : h.name);

const at = (h: Happening) => (h.at ? timestampDate(h.at) : new Date(0));

/** The last things that happened in a project, for its first page (ADR-0078). */
export function LatelyCard({ projectId }: { projectId: string }) {
  const { data, error } = useQuery(
    LatelyService.method.listLately,
    { accountId: projectId, limit: 4 },
    { retry: false, refetchInterval: 60_000 },
  );
  const all = data?.happenings ?? [];
  return (
    <Card title="Lately" className="flex flex-col [&>div:last-child]:flex-1">
      <div className="flex h-full flex-col gap-3">
        {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
        {data && all.length === 0 && (
          <p className="text-fg-muted">Nothing has happened here in the last 90 days.</p>
        )}
        <ul className="flex flex-col gap-3">
          {all.map((h) => (
            <li key={h.id} className="flex justify-between gap-3.5">
              <span className="min-w-0 [overflow-wrap:anywhere]">
                {`${whoDid(h)} ${h.brief}`.trim()}
              </span>{" "}
              <span className="whitespace-nowrap text-fg-muted">{lately(at(h))}</span>
            </li>
          ))}
        </ul>
        <p className="mt-auto pt-1 font-medium">
          <SectionLink projectId={projectId} section="lately">
            All that happened
          </SectionLink>
        </p>
      </div>
    </Card>
  );
}

const kinds = [
  { value: "all", label: "All", kind: LatelyKind.UNSPECIFIED },
  { value: "sites", label: "Sites", kind: LatelyKind.SITES },
  { value: "email", label: "Email", kind: LatelyKind.EMAIL },
  { value: "files", label: "Files", kind: LatelyKind.FILES },
  { value: "people", label: "People", kind: LatelyKind.PEOPLE },
] as const;

/** All that happened in the last 90 days, by day. */
export function LatelyPage({ projectId, canManage }: { projectId: string; canManage: boolean }) {
  const [kind, setKind] = useState<(typeof kinds)[number]["value"]>("all");
  const { data, error, fetchNextPage, hasNextPage, isFetching, refetch } = useInfiniteQuery(
    LatelyService.method.listLately,
    {
      accountId: projectId,
      kind: kinds.find((k) => k.value === kind)?.kind ?? LatelyKind.UNSPECIFIED,
      before: "",
      limit: 30,
    },
    {
      pageParamKey: "before",
      getNextPageParam: (page) => page.next || undefined,
      placeholderData: keepPreviousData,
      retry: false,
    },
  );
  const all = data?.pages.flatMap((p) => p.happenings) ?? [];
  const days = new Map<string, Happening[]>();
  for (const h of all) {
    const day = dayHeading(at(h));
    days.set(day, [...(days.get(day) ?? []), h]);
  }
  return (
    <>
      <PageHead
        title="What happened lately"
        back={
          <SectionLink projectId={projectId} section="overview">
            Home
          </SectionLink>
        }
        actions={
          <SegmentedControl
            legend="About what"
            hideLegend
            name="about"
            options={kinds}
            value={kind}
            onChange={setKind}
          />
        }
      >
        What you, your people and your host did here.
      </PageHead>
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {!data && !error && <p className="text-fg-muted">Loading…</p>}
      {data && all.length === 0 && (
        <p className="text-fg-muted">There is nothing of that in the last 90 days.</p>
      )}
      {[...days].map(([day, list]) => (
        <section key={day} aria-label={day} className="flex flex-col gap-2.5">
          <h2 className="text-lg font-semibold">{day}</h2>
          <ul className="divide-y divide-line rounded-xl border border-line bg-surface px-4 sm:px-5">
            {list.map((h) => (
              <Entry
                key={h.id}
                h={h}
                projectId={projectId}
                canManage={canManage}
                onChange={refetch}
              />
            ))}
          </ul>
        </section>
      ))}
      {hasNextPage && (
        <div>
          <Button busy={isFetching} onClick={() => void fetchNextPage()}>
            Show what was before that
          </Button>
        </div>
      )}
    </>
  );
}

/** What else there is to say: since when, where, and until when it can come back. */
function details(h: Happening): string {
  const parts = [
    h.since &&
      `From ${clockTime(timestampDate(h.since))} on${h.more ? `, ${h.more.charAt(0).toLowerCase()}${h.more.slice(1)}` : ""}`,
    !h.since && h.more,
    h.backUntil && `You can have it back until ${formatDate(h.backUntil)}`,
  ];
  return parts.filter(Boolean).join(". ");
}

const faces: Record<LatelyActor, string> = {
  [LatelyActor.UNSPECIFIED]: "bg-track text-fg-muted",
  [LatelyActor.YOU]: "bg-primary-soft text-primary-fg",
  [LatelyActor.PERSON]: "bg-track text-fg",
  [LatelyActor.HOST]: "bg-primary text-on-primary",
  [LatelyActor.PROGRAM]: "bg-track text-fg",
};

function Entry({
  h,
  projectId,
  canManage,
  onChange,
}: {
  h: Happening;
  projectId: string;
  canManage: boolean;
  onChange: () => Promise<unknown>;
}) {
  const me = useCurrentUser().data?.user?.name ?? "";
  const sites = useQuery(SiteService.method.listSites, { projectId }).data?.sites;
  const client = createClient(SiteService, useTransport());
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const name = whoDid(h);
  const site = sites?.find((s) => s.id === h.siteId);
  const more = details(h);

  async function bringBack() {
    setBusy(true);
    setError(undefined);
    try {
      const { leftOut } = await client.putSiteBack({ siteId: h.goneSiteId });
      if (leftOut.length > 0) setError(`The site is back, but not all of it. ${leftOut.join(" ")}`);
      await onChange();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <li className="flex flex-wrap items-center gap-x-4 gap-y-2 py-3 text-sm">
      <span
        aria-hidden
        className={`grid size-9 shrink-0 place-items-center rounded-full text-xs font-semibold ${faces[h.actor]}`}
      >
        {initials(h.actor === LatelyActor.YOU ? me : name) || "–"}
      </span>
      <div className="min-w-36 flex-1 basis-0">
        <p className="[overflow-wrap:anywhere]">
          {name && <span className="font-semibold">{name} </span>}
          {h.what}
        </p>
        {more && <p className="text-fg-muted [overflow-wrap:anywhere]">{more}</p>}
        {error && <Notice tone="warning">{error}</Notice>}
      </div>
      <time className="min-w-12 sm:order-last text-end whitespace-nowrap text-fg-muted tabular-nums">
        {clockTime(at(h))}
      </time>
      {canManage && h.wayBack === WayBack.WORDPRESS && site && (
        // That page knows whether the copy is still there, and says what would be lost.
        <Link
          to={projectPath}
          params={siteParams(site)}
          className={`${buttonClasses()} max-sm:ms-13`}
        >
          Have the old state back
        </Link>
      )}
      {canManage && h.wayBack === WayBack.SITE && (
        <Button busy={busy} className="max-sm:ms-13" onClick={() => void bringBack()}>
          Bring it back
        </Button>
      )}
    </li>
  );
}
