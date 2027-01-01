// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import {
  AgainService,
  LimitKind,
  type ListRightsResponse,
  OfferState,
  PlanService,
  ProductKind,
  type Subscription,
  SubscriptionService,
  TermsService,
} from "@innkeeper/api";
import {
  Button,
  buttonClasses,
  Card,
  Columns,
  Meter,
  Notice,
  Thing,
  Things,
  textLink,
  thingLink,
} from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { ChevronRight, Globe, Package, Plus, Users } from "lucide-react";
import { type ReactNode, useState } from "react";
import { errorMessage } from "../../../lib/errors.ts";
import { hasText, priceParts, untilText } from "../../../lib/having.ts";
import { moneyText } from "../../../lib/money.ts";
import { limitInfo, limitName } from "../../../lib/plans.ts";
import { projectPath, sectionParams } from "../../../lib/projects.ts";
import { periods } from "../../../lib/sales.ts";
import { Opens } from "../../Opens.tsx";
import { canChange } from "../ChangeIt.tsx";
import { goesOn, nameOf } from "../EndIt.tsx";
import { Offer } from "../Offer.tsx";
import { OwnTerms } from "../OwnTerms.tsx";
import { Ends, Less, SubscriptionItem, whatItIs } from "../SubscriptionItem.tsx";
import { useRights, Waiting } from "../WithdrawIt.tsx";
import { OneThing, type Part } from "./OneThing.tsx";

/** What a customer has, for its owners in the panel (ADR-0045, decision 23, and ADR-0082). */
export function CustomerHas({
  customerId,
  head,
  name,
  canManage = false,
}: {
  customerId: string;
  /** The title, with all of it in a sentence. */
  head: (says?: string) => ReactNode;
  /** Whose it is, if there are several. */
  name?: string;
  /** Whether they may order, change and end something. */
  canManage?: boolean;
}) {
  const { data, error, isPending } = useQuery(SubscriptionService.method.listSubscriptions, {
    customerId,
  });
  const rights = useRights(customerId, canManage);
  const [open, setOpen] = useState<{ id: string; part?: Part }>();
  const now = data?.subscriptions.filter((s) => !s.endedAt) ?? [];
  const ended = data?.subscriptions.filter((s) => s.endedAt) ?? [];
  const plans = now.filter((s) => s.kind === ProductKind.HOSTING);
  const others = now.filter((s) => s.kind !== ProductKind.HOSTING);
  const one = now.find((s) => s.id === open?.id);
  const asked = canManage ? now.filter((s) => s.offer?.state === OfferState.ASKED) : [];
  const props = (s: Subscription) => ({
    subscription: s,
    canManage,
    onOpen: (part?: Part) => setOpen({ id: s.id, part }),
  });
  const project = plans.find((s) => s.projectId)?.projectId;
  const texts = useQuery(TermsService.method.listAgreements, { customerId }).data?.terms;
  const agrees = texts?.some((t) => t.asked);
  const terms = <OwnTerms customerId={customerId} name={name} />;
  return (
    <>
      {head(data && hasText(now))}
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      <Questions customerId={customerId} rights={rights} asked={asked} />
      {/* What they have to agree to is no small print at the end. */}
      {agrees && terms}
      <Columns
        beside={
          <>
            {canManage && <SomethingMore customerId={customerId} />}
            {canManage && now.length > 0 && <IfYouEnd projectId={project} />}
          </>
        }
      >
        {isPending && <p className="text-fg-muted">Loading…</p>}
        {data && now.length === 0 && (
          <Card title={ended.length > 0 ? "Nothing now" : "Nothing yet"}>
            <p className="text-fg-muted">
              {ended.length > 0
                ? "What you had has ended. It is below."
                : "Once you have ordered something, it stands here."}
            </p>
          </Card>
        )}
        {plans.map((s) => (
          <Plan key={s.id} {...props(s)} />
        ))}
        {others.length > 0 && (
          <Things label="What you have besides">
            {others.map((s) => (
              <Other key={s.id} {...props(s)} />
            ))}
          </Things>
        )}
        {ended.length > 0 && <Had ended={ended} />}
        {!agrees && terms}
      </Columns>
      <OneThing
        customerId={customerId}
        subscription={one}
        part={open?.part}
        rights={rights}
        canManage={canManage}
        onClose={() => setOpen(undefined)}
      />
    </>
  );
}

/** What somebody has to answer: another price, and what somebody withdrew from without signing in. */
function Questions({
  customerId,
  rights,
  asked,
}: {
  customerId: string;
  rights?: ListRightsResponse;
  asked: Subscription[];
}) {
  if (!rights?.waiting.length && asked.length === 0) return null;
  return (
    <div className="flex flex-col gap-3">
      <Waiting customerId={customerId} rights={rights} />
      {asked.map((s) => (
        <Card key={s.id} title={`Another price for ${nameOf(s)}`}>
          <Offer customerId={customerId} subscription={s} />
        </Card>
      ))}
    </div>
  );
}

interface One {
  subscription: Subscription;
  canManage: boolean;
  onOpen: (part?: Part) => void;
}

/** A plan, with what its project uses of it. */
function Plan({ subscription: s, canManage, onOpen }: One) {
  const price = priceParts(s);
  const name = nameOf(s);
  return (
    <section
      aria-label={name}
      className="flex flex-col gap-5 rounded-xl border border-line bg-surface p-5 text-sm sm:p-6"
    >
      <div className="flex flex-wrap items-start justify-between gap-x-6 gap-y-3">
        <div className="min-w-0 flex-1 basis-60">
          <h2 className="text-2xl font-semibold [overflow-wrap:anywhere]">{s.productName}</h2>
          <p className="mt-0.5 text-fg-muted">
            {s.productDescription && `${s.productDescription} `}
            {s.projectRemoved ? (
              `Its project ${s.projectName} was removed.`
            ) : s.projectName ? (
              <>
                For the project{" "}
                <Link
                  to={projectPath}
                  params={sectionParams(s.projectId, "overview")}
                  className={textLink}
                >
                  {s.projectName}
                </Link>
              </>
            ) : (
              "No project is in it yet."
            )}
          </p>
        </div>
        {price && (
          <p className="sm:text-end">
            <span className="block text-2xl font-semibold tabular-nums">{price.amount}</span>{" "}
            <span className="text-fg-muted">
              <span>{price.after}</span>
              {price.tax && (
                <>
                  {" "}
                  <span className="block">{price.tax}</span>
                </>
              )}
            </span>
          </p>
        )}
      </div>
      <Less subscription={s} />
      <Ends subscription={s} />
      {s.projectId && !s.projectRemoved && <Uses projectId={s.projectId} />}
      <div className="flex flex-wrap items-center gap-2.5">
        {canManage && canChange(s) && (
          <Button
            size="md"
            onClick={() => onOpen("change")}
            aria-label={`Take another plan: ${name}`}
          >
            Take another plan
          </Button>
        )}
        {s.projectId && !s.projectRemoved && (
          <Link
            to={projectPath}
            params={sectionParams(s.projectId, "use")}
            className={buttonClasses({ size: "md" })}
          >
            What it does all day<span className="sr-only">: {s.projectName}</span>
          </Link>
        )}
        {/* All about it is there, too, whichever of them somebody chooses. */}
        {!(canManage && goesOn(s)) && (
          <Button size="md" onClick={() => onOpen()} aria-label={`More: ${name}`}>
            More
          </Button>
        )}
        {canManage && goesOn(s) && (
          <Button
            size="md"
            variant="ghost"
            onClick={() => onOpen("end")}
            aria-label={`${s.endsOn ? "It ends" : "End it"}…: ${name}`}
          >
            {s.endsOn ? "It ends…" : "End it…"}
          </Button>
        )}
      </div>
    </section>
  );
}

/** The limits that people know: how much of them is used. */
const shown = [LimitKind.DISK_SPACE, LimitKind.SITES, LimitKind.MAILBOXES, LimitKind.DATABASES];

function Uses({ projectId }: { projectId: string }) {
  const { data } = useQuery(PlanService.method.readProjectLimits, { projectId }, { retry: false });
  const limits = shown.flatMap((kind) => {
    const l = data?.limits?.limits.find((x) => x.kind === kind);
    const info = limitInfo(kind);
    return l?.most && l.used !== undefined && info
      ? [{ kind, info, used: l.used, most: l.most }]
      : [];
  });
  if (limits.length === 0) return null;
  return (
    <div className="grid gap-x-7 gap-y-4 sm:grid-cols-2">
      {limits.map(({ kind, info, used, most }) => (
        <Meter
          key={kind}
          label={limitName(info)}
          value={Number(used)}
          max={Number(most)}
          format={(n) => info.text(BigInt(Math.round(n)))}
          // All five of five sites is no cause for alarm.
          warnAt={kind === LimitKind.DISK_SPACE ? undefined : 1.01}
          dangerAt={kind === LimitKind.DISK_SPACE ? undefined : 1.01}
        />
      ))}
    </div>
  );
}

const icons: Partial<Record<ProductKind, typeof Globe>> = {
  [ProductKind.DOMAIN]: Globe,
  [ProductKind.EXTRA]: Plus,
  [ProductKind.RESELLING]: Users,
};

/** A domain, an extra or something else. */
function Other({ subscription: s, canManage, onOpen }: One) {
  const Icon = icons[s.kind] ?? Package;
  const price = priceParts(s);
  const what = s.kind === ProductKind.DOMAIN ? "" : whatItIs(s);
  const says = [what, s.projectName && `for ${s.projectName}`, untilText(s)].filter(Boolean);
  return (
    <Thing
      icon={<Icon size={20} />}
      quiet
      title={
        <button type="button" className={thingLink} onClick={() => onOpen()}>
          {s.productName}
        </button>
      }
      aside={
        price && (
          <span className="block text-end max-sm:hidden">
            <span className="font-semibold tabular-nums">{price.amount}</span>{" "}
            <span className="text-fg-muted">{price.after}</span>
          </span>
        )
      }
      actions={
        <>
          {canManage && goesOn(s) && !s.endsWith && (
            <span className="max-sm:hidden">
              <Button
                onClick={() => onOpen("end")}
                aria-label={`${s.endsOn ? "It ends" : "End it"}…: ${nameOf(s)}`}
              >
                {s.endsOn ? "It ends…" : "End it…"}
              </Button>
            </span>
          )}
          {/* On a phone, that is one tap further. */}
          <ChevronRight
            aria-hidden
            size={18}
            className="pointer-events-none text-fg-muted sm:hidden rtl:rotate-180"
          />
        </>
      }
    >
      {price && (
        <span className="sm:hidden">
          {price.amount} {price.after}
          {says.length > 0 && " · "}
        </span>
      )}
      {says.join(" · ")}
    </Thing>
  );
}

function Had({ ended }: { ended: Subscription[] }) {
  const [open, setOpen] = useState(false);
  return (
    <div className="rounded-xl border border-line bg-surface px-5 text-sm">
      <Opens
        title="What you had"
        says={ended.length === 1 ? "One thing" : `${ended.length} things`}
        open={open}
        onToggle={() => setOpen(!open)}
      >
        <ul aria-label="What you had" className="divide-y divide-line">
          {ended.map((s) => (
            <SubscriptionItem key={s.id} subscription={s} />
          ))}
        </ul>
      </Opens>
    </div>
  );
}

/** How many goods stand here at once. All of them are on the page on which one orders. */
const goodsAtOnce = 4;

/** What somebody can order besides. */
function SomethingMore({ customerId }: { customerId: string }) {
  const { data } = useQuery(AgainService.method.listGoods, { customerId }, { retry: false });
  const goods = data?.shop?.open ? data.shop.goods : [];
  if (goods.length === 0 && !data?.domains) return null;
  const row = (
    key: string,
    title: string,
    says: string,
    which: { what?: "domain"; product?: string } = {},
  ) => (
    <li key={key}>
      <Link
        to="/panel/order"
        search={{ customer: customerId, ...which }}
        className="group flex items-center gap-3 py-3 focus-visible:outline-2 focus-visible:outline-focus"
      >
        <span className="flex min-w-0 flex-1 flex-col">
          <span className="font-medium group-hover:underline">{title}</span>
          <span className="text-fg-muted">{says}</span>
        </span>
        <ChevronRight aria-hidden size={18} className="shrink-0 text-fg-muted rtl:rotate-180" />
      </Link>
    </li>
  );
  return (
    <Card title="Something more">
      <ul aria-label="Something more" className="-my-3 divide-y divide-line">
        {data?.domains &&
          row("domain", "A domain", "Look whether a name is free", { what: "domain" })}
        {goods.slice(0, goodsAtOnce).map((g) => {
          const [first] = g.offers;
          const after = periods.find((p) => p.value === first?.period)?.after ?? "";
          const costs = first?.each
            ? `${g.offers.length > 1 ? "From " : ""}${moneyText(first.each)} ${after}`
            : g.description;
          return row(g.productId, g.name, costs, { product: g.productId });
        })}
        {goods.length > goodsAtOnce && row("all", "All that there is", `${goods.length} things`)}
      </ul>
    </Card>
  );
}

function IfYouEnd({ projectId }: { projectId: string | undefined }) {
  return (
    <Card title="If you end something">
      <p className="text-fg-muted">
        It works until the last day that is paid. You can take it back until then. After that it
        stands still.
        {projectId && (
          <>
            {" "}
            You can{" "}
            <Link
              to={projectPath}
              params={sectionParams(projectId, "backups")}
              className={textLink}
            >
              take all of it along
            </Link>{" "}
            at any time.
          </>
        )}
      </p>
    </Card>
  );
}
