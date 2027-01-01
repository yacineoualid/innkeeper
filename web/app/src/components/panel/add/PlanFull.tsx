// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  type Account,
  ChangeService,
  type Limit,
  LimitKind,
  MonitorService,
  ProductKind,
  type ProjectLimits,
  type Site,
  SiteService,
  SubscriptionService,
} from "@innkeeper/api";
import { Button, buttonClasses, Dialog, DialogClose, Notice } from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { type ReactNode, useState } from "react";
import { fullText } from "../../../lib/adding.ts";
import { errorMessage } from "../../../lib/errors.ts";
import { addressOf, viewsOf } from "../../../lib/glance.ts";
import { moneyText } from "../../../lib/money.ts";
import { describeLimit, limitInfo, limitName } from "../../../lib/plans.ts";
import { periods } from "../../../lib/sales.ts";
import { isStaff, useCurrentUser } from "../../../lib/session.ts";
import { canChange, Follows, pays } from "../../sales/ChangeIt.tsx";

const shown = [LimitKind.SITES, LimitKind.DISK_SPACE, LimitKind.MAILBOXES];

/** What a plan has room for, of what people look at. */
function Has({ limits }: { limits: Pick<Limit, "kind" | "most">[] }) {
  return (
    <dl className="divide-y divide-line border-t border-line text-sm">
      {shown.map((kind) => {
        const l = limits.find((x) => x.kind === kind);
        const info = limitInfo(kind);
        if (!l || !info) return null;
        return (
          <div key={kind} className="flex justify-between gap-3 py-2.5">
            <dt>{limitName(info)}</dt>
            <dd className="font-semibold">{describeLimit(l)}</dd>
          </div>
        );
      })}
    </dl>
  );
}

const card = "flex min-w-0 flex-col gap-4 rounded-xl border bg-surface p-6";

/** That a plan has no room for another site, before anybody types anything: the next plan, or make room (ADR-0081). */
export function PlanFull({
  project,
  room,
  limits,
  sites,
  head,
}: {
  project: Account;
  room: { most: number; used: number };
  limits?: ProjectLimits;
  sites: Site[];
  head: (says: ReactNode) => ReactNode;
}) {
  const staff = isStaff(useCurrentUser().data);
  const queries = useQueryClient();
  const transport = useTransport();
  const theirs = useQuery(
    SubscriptionService.method.listSubscriptions,
    { customerId: project.customerId },
    { enabled: !staff && !!project.customerId, retry: false },
  );
  const has = theirs.data?.subscriptions.find(
    (s) => s.projectId === project.id && s.kind === ProductKind.HOSTING && canChange(s),
  );
  const choices = useQuery(
    ChangeService.method.listChoices,
    { customerId: project.customerId, subscriptionId: has?.id ?? "" },
    { enabled: !!has, retry: false },
  );
  // The cheapest with more room, for as long as they pay now.
  const next = choices.data?.choices.find((c) => {
    const l = c.limits.find((x) => x.kind === LimitKind.SITES);
    const more = l && (l.most === undefined || Number(l.most) > room.used);
    return more && c.tooMuch.length === 0 && c.price?.period === has?.price?.period;
  });
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();

  async function change() {
    setBusy(true);
    setError(undefined);
    try {
      await createClient(ChangeService, transport).changeSubscription({
        customerId: project.customerId,
        subscriptionId: has?.id,
        priceId: next?.price?.id,
      });
      await queries.invalidateQueries();
    } catch (e) {
      setError(errorMessage(e));
      setBusy(false);
    }
  }

  const loading = theirs.isLoading || choices.isLoading;
  return (
    <>
      {head(staff ? fullText(room).replace(/^Your/, "The project's") : fullText(room))}
      <div className="grid items-stretch gap-4.5 md:grid-cols-2">
        <section aria-label="What you have" className={`${card} border-line`}>
          <div className="flex items-baseline justify-between gap-3">
            <h2 className="text-lg font-semibold">{limits?.planName || "The plan"}</h2>
            {has?.pays?.gross && (
              <span className="font-semibold">
                {moneyText(has.pays.gross)}{" "}
                {periods.find((p) => p.value === has.price?.period)?.after}
              </span>
            )}
          </div>
          <Has limits={limits?.limits ?? []} />
          <p className="text-sm text-fg-muted">
            {staff ? "What the project has." : "What you have."}
          </p>
        </section>
        {next ? (
          <section aria-label="What comes next" className={`${card} border-2 border-primary-fg`}>
            <div className="flex items-baseline justify-between gap-3">
              <h2 className="text-lg font-semibold">{next.productName}</h2>
              <span className="font-semibold">{pays(next)}</span>
            </div>
            <Has limits={next.limits} />
            <div className="text-sm">
              <Follows choice={next} atOnce={false} staff={false} reseller={false} />
            </div>
            {error && <Notice tone="danger">{error}</Notice>}
            <Button
              variant="primary"
              size="md"
              busy={busy}
              className="mt-auto text-base"
              onClick={() => void change()}
            >
              Change to {next.productName}
            </Button>
          </section>
        ) : (
          !loading && (
            <section aria-label="What comes next" className={`${card} border-line`}>
              <h2 className="text-lg font-semibold">More room</h2>
              {staff ? (
                <>
                  <p>Give the project another plan, or a limit of its own.</p>
                  <div>
                    <Link to="/console/accounts" className={buttonClasses()}>
                      To its plan
                    </Link>
                  </div>
                </>
              ) : (
                <>
                  <p>
                    {theirs.error || choices.error
                      ? "Whoever orders for you can take a bigger plan: under Products."
                      : "There is no bigger plan to order here. Ask us, and we find a way."}
                  </p>
                  <div>
                    <Link to="/panel/help" className={buttonClasses()}>
                      Ask for help
                    </Link>
                  </div>
                </>
              )}
            </section>
          )
        )}
      </div>
      <MakeRoom project={project} sites={sites} />
    </>
  );
}

/** The sites, those first that hardly anybody opens, and a way to remove one. */
function MakeRoom({ project, sites }: { project: Account; sites: Site[] }) {
  const queries = useQueryClient();
  const client = createClient(SiteService, useTransport());
  const views = useQuery(
    MonitorService.method.listPageViews,
    { accountId: project.id },
    { retry: false },
  ).data?.sites;
  const [error, setError] = useState<string>();
  if (sites.length === 0) return null;
  const all = sites
    .map((site) => {
      const v = views && viewsOf(views, site.id);
      return { site, n: v ? v.reduce((sum, d) => sum + d, 0) : undefined };
    })
    .sort((a, b) => (a.n ?? Number.POSITIVE_INFINITY) - (b.n ?? Number.POSITIVE_INFINITY));
  return (
    <section
      aria-labelledby="make-room"
      className="flex flex-col gap-2 rounded-xl border border-line bg-surface p-5 sm:p-6"
    >
      <h2 id="make-room" className="text-lg font-semibold">
        Or make room
      </h2>
      <p className="text-sm text-fg-muted">What you remove can be had back for 30 days.</p>
      {error && <Notice tone="danger">{error}</Notice>}
      <ul aria-label="Sites that can go" className="divide-y divide-line border-t border-line">
        {all.map(({ site, n }) => (
          <li key={site.id} className="flex flex-wrap items-center gap-x-4 gap-y-2 py-2.5 text-sm">
            <span className="min-w-0 flex-[1_1_14rem]">
              <span className="font-semibold">{site.name}</span>
              <span className="block text-fg-muted [overflow-wrap:anywhere]">
                {addressOf(site) ?? "No address yet"}
              </span>
            </span>
            <span className="flex-[0_1_14rem] text-fg-muted">
              {n !== undefined && `${n.toLocaleString("en")} page views in 14 days`}
            </span>
            <Dialog
              title={`Remove ${site.name}?`}
              description="Visitors no longer get it from then on."
              trigger={<Button aria-label={`Remove ${site.name}…`}>Remove…</Button>}
              footer={
                <>
                  <DialogClose asChild>
                    <Button>Cancel</Button>
                  </DialogClose>
                  <DialogClose asChild>
                    <Button
                      variant="danger"
                      onClick={async () => {
                        setError(undefined);
                        try {
                          await client.removeSite({ id: site.id });
                          await queries.invalidateQueries();
                        } catch (e) {
                          setError(errorMessage(e));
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
                Its files and its database stay where they are. For 30 days, you can put the site
                back as it was, once there is room for it.
              </p>
            </Dialog>
          </li>
        ))}
      </ul>
    </section>
  );
}
