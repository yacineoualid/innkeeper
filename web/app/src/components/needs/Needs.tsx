// SPDX-License-Identifier: AGPL-3.0-only

import { type OpenNeed, OpenNeedKind } from "@innkeeper/api";
import { buttonClasses, NeedsLater, NeedsYou, Notice, needButton } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import {
  Archive,
  ArrowLeftRight,
  Boxes,
  CircleArrowUp,
  CreditCard,
  FileText,
  Flag,
  Globe,
  HardDrive,
  Landmark,
  type LucideIcon,
  Mail,
  MessagesSquare,
  PanelsTopLeft,
  Receipt,
  Server,
  ShieldAlert,
  ShoppingCart,
} from "lucide-react";
import type { ReactNode } from "react";
import { linkOf, others, waiting, when } from "../../lib/needs.ts";
import { useCurrentUser } from "../../lib/session.ts";
import { useWide } from "../../lib/wide.ts";
import { DiskSketch } from "../servers/DiskForecast.tsx";
import { RemindLater, usePutAway } from "./Later.tsx";

const icons: Record<OpenNeedKind, LucideIcon> = {
  [OpenNeedKind.UNSPECIFIED]: Flag,
  [OpenNeedKind.SITE]: PanelsTopLeft,
  [OpenNeedKind.PROJECT]: Boxes,
  [OpenNeedKind.BACKUP]: Archive,
  [OpenNeedKind.TICKET]: MessagesSquare,
  [OpenNeedKind.REPORT]: Flag,
  [OpenNeedKind.ORDER]: ShoppingCart,
  [OpenNeedKind.BILL]: Receipt,
  [OpenNeedKind.PAYMENT]: Landmark,
  [OpenNeedKind.CARD]: CreditCard,
  [OpenNeedKind.DOMAIN]: Globe,
  [OpenNeedKind.MOVE]: ArrowLeftRight,
  [OpenNeedKind.SERVER]: Server,
  [OpenNeedKind.DISK]: HardDrive,
  [OpenNeedKind.SECURITY]: ShieldAlert,
  [OpenNeedKind.UPDATE]: CircleArrowUp,
  [OpenNeedKind.EMAIL]: Mail,
  [OpenNeedKind.TERMS]: FileText,
  [OpenNeedKind.SPACE]: HardDrive,
};

/** A way to where something is settled. Several say "Look at it", so each says what it is about. */
function To({
  need,
  className,
  children,
}: {
  need: OpenNeed;
  className: string;
  /** The words of the link, if they are not what there is to do. */
  children?: ReactNode;
}) {
  const { to, search, hash } = linkOf(need.link);
  return (
    <Link
      to={to}
      search={search}
      hash={hash}
      className={className}
      aria-label={children ? undefined : `${need.action}: ${need.title}`}
    >
      {children ?? need.action}
    </Link>
  );
}

function Icon({ kind, size }: { kind: OpenNeedKind; size: number }) {
  const Shape = icons[kind] ?? Flag;
  return <Shape size={size} strokeWidth={1.8} />;
}

/** Those that are lit: each with what settles it, and a clock. */
export function LitNeeds({
  needs,
  label,
  more,
  settle,
}: {
  needs: OpenNeed[];
  label?: string;
  more?: ReactNode;
  /** What settles it on the page where it is. Without that, its button leads to where that is. */
  settle?: (n: OpenNeed) => ReactNode;
}) {
  const looks = useCurrentUser().data?.look;
  const { put, error } = usePutAway();
  return (
    <>
      {error && <Notice tone="danger">{error}</Notice>}
      <NeedsYou
        label={label}
        more={more}
        needs={needs.map((n) => ({
          id: n.id,
          icon: <Icon kind={n.kind} size={26} />,
          title: n.title,
          children: n.why,
          when: when(n),
          action: settle?.(n) ?? <To need={n} className={needButton} />,
          aside: !looks && <RemindLater lit need={n} onChoose={(until) => void put(n, until)} />,
        }))}
      />
    </>
  );
}

/** Those that can wait a little. On a phone, the title leads there, and there is no button. */
export function QuietNeeds({ needs, label }: { needs: OpenNeed[]; label: string }) {
  const looks = useCurrentUser().data?.look;
  const wide = useWide();
  const { put, error } = usePutAway();
  return (
    <>
      {error && <Notice tone="danger">{error}</Notice>}
      <NeedsLater
        label={label}
        needs={needs.map((n) => ({
          id: n.id,
          icon: <Icon kind={n.kind} size={20} />,
          title: wide ? (
            n.title
          ) : (
            <To need={n} className="underline-offset-4 hover:underline">
              {n.title}
            </To>
          ),
          children: n.why,
          picture: wide && n.kind === OpenNeedKind.DISK && <DiskSketch link={n.link} />,
          when: when(n),
          action: wide && <To need={n} className={`${buttonClasses()} min-w-28`} />,
          aside: !looks && <RemindLater need={n} onChoose={(until) => void put(n, until)} />,
        }))}
      />
    </>
  );
}

/** How many the first page shows. */
const shown = 3;

/** The first of what waits, for a first page, and a way to the rest. */
export function FirstNeeds({
  needs,
  all,
  settle,
}: {
  needs: OpenNeed[];
  all: "/console/needs" | "/panel/needs";
  settle?: (n: OpenNeed) => ReactNode;
}) {
  const here = waiting(needs);
  // One more is shown, and not only spoken of.
  const first = here.length === shown + 1 ? here : here.slice(0, shown);
  const rest = here.slice(first.length);
  // What is put away is found on the list, too.
  const away = needs.length - here.length;
  return (
    <LitNeeds
      needs={first}
      settle={settle}
      more={
        (rest.length > 0 || away > 0) && (
          <Link to={all}>
            {rest.length > 0 ? others(rest) : `And ${away} that you have put away`}
          </Link>
        )
      }
    />
  );
}
