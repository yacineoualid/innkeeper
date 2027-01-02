// SPDX-License-Identifier: AGPL-3.0-only

import { timestampDate, timestampMs } from "@bufbuild/protobuf/wkt";
import { useQuery } from "@connectrpc/connect-query";
import {
  type ForecastDiskResponse,
  type GrowingProject,
  MonitorService,
  NodeService,
} from "@innkeeper/api";
import { buttonClasses, Card, Notice, PageHead, useWidth } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { errorMessage } from "../../lib/errors.ts";
import { formatShare } from "../../lib/monitor.ts";
import { linkOf } from "../../lib/needs.ts";
import { formatBytes } from "../../lib/nodes.ts";
import { sectionParams } from "../../lib/projects.ts";
import { can, Permission, useCurrentUser } from "../../lib/session.ts";
import { Feature, useInstallation } from "../../lib/setup.ts";

const day = 86_400_000;
const longDay = (at: Date | number) =>
  new Date(at).toLocaleDateString(undefined, { day: "numeric", month: "long" });

const useForecast = (nodeId: string, path: string) =>
  useQuery(
    MonitorService.method.forecastDisk,
    { nodeId, path },
    { enabled: nodeId !== "", retry: false, staleTime: 10 * 60_000 },
  );

/** Where each day of a forecast is in a picture, and where it is full. */
function places(
  f: ForecastDiskResponse,
  box: { left: number; right: number; top: number; bottom: number },
) {
  const size = Number(f.sizeBytes);
  const known = f.days.flatMap((d) =>
    d.at ? [{ at: timestampMs(d.at), share: Number(d.usedBytes) / size }] : [],
  );
  const first = known[0];
  const last = known[known.length - 1];
  if (!first || !last || size === 0) return undefined;
  const full = f.fullAt && timestampMs(f.fullAt);
  // The two weeks to come are there, also if nothing happens in them.
  const until = Math.max(full ?? 0, last.at) + (full ? day / 2 : 7 * day);
  const lowest = Math.min(...known.map((k) => k.share));
  const low = Math.max(0, Math.floor(lowest * 10 - 0.2) / 10);
  const x = (at: number) =>
    box.left + ((at - first.at) / (until - first.at)) * (box.right - box.left);
  const y = (share: number) =>
    box.bottom - ((share - low) / (1 - low || 1)) * (box.bottom - box.top);
  const line = known.map((k) => [x(k.at), y(k.share)] as const);
  return { x, y, first, last, full, low, line };
}

const path = (points: (readonly [number, number])[]) =>
  points.map(([x, y], i) => `${i ? "L" : "M"}${x.toFixed(1)} ${y.toFixed(1)}`).join("");

/** How a disk filled up, small, for a line of the list. */
export function DiskSketch({ link }: { link: string }) {
  const { to, search } = linkOf(link);
  const nodeId = /^\/console\/servers\/([^/]+)\/disk$/.exec(to)?.[1] ?? "";
  const { data } = useForecast(nodeId, search?.path ?? "/");
  const p = data && places(data, { left: 3, right: 140, top: 6, bottom: 36 });
  if (!p) return null;
  const now = [p.x(p.last.at), p.y(p.last.share)] as const;
  return (
    <svg
      aria-hidden="true"
      viewBox="0 0 150 40"
      width="150"
      height="40"
      fill="none"
      className="shrink-0"
      strokeLinecap="round"
      strokeLinejoin="round"
    >
      <path d={`M2 ${p.y(1)}h146`} className="stroke-line" strokeWidth="1.5" />
      <path d={path(p.line)} className="stroke-fg" strokeWidth="2.4" />
      {p.full && (
        <>
          <path
            d={path([now, [p.x(p.full), p.y(1)]])}
            className="stroke-fg"
            strokeWidth="2.4"
            strokeDasharray="1 6"
          />
          <circle
            cx={p.x(p.full)}
            cy={p.y(1)}
            r="4"
            className="fill-lamp stroke-fg"
            strokeWidth="1.5"
          />
        </>
      )}
    </svg>
  );
}

/** The two weeks that were, and what comes if it goes on like that. */
function DiskChart({ f, name }: { f: ForecastDiskResponse; name: string }) {
  const [plot, width] = useWidth(1000);
  const p = places(f, { left: 52, right: width - 14, top: 16, bottom: 202 });
  if (!p) return null;
  const step = p.low < 0.5 ? 0.25 : 0.1;
  const lines = Array.from({ length: Math.floor((1 - p.low) / step + 0.01) + 1 }, (_, i) =>
    Number((1 - i * step).toFixed(2)),
  );
  const now = [p.x(p.last.at), p.y(p.last.share)] as const;
  const end = p.full ? p.x(p.full) : width;
  // The title says the day, too, so it goes where it would stand on something else.
  const room = end - now[0] > 170;
  const label = `${name} from ${longDay(p.first.at)} to ${longDay(p.last.at)}: from ${formatShare(p.first.share)} to ${formatShare(p.last.share)}${p.full ? `, and full on ${longDay(p.full)} if that goes on` : ""}`;
  return (
    <div ref={plot}>
      <svg
        role="img"
        aria-label={label}
        width={width}
        height="230"
        className="block max-w-full"
        fill="none"
        strokeLinecap="round"
        strokeLinejoin="round"
      >
        {lines.map((share) => (
          <g key={share}>
            <path d={`M48 ${p.y(share)}H${width}`} className="stroke-line" strokeWidth="1" />
            <text x="40" y={p.y(share) + 4} textAnchor="end" className="fill-fg-muted text-xs">
              {formatShare(share)}
            </text>
          </g>
        ))}
        <path
          d={`M${now[0]} 16V202`}
          className="stroke-line-strong"
          strokeWidth="1"
          strokeDasharray="3 4"
        />
        <path d={path(p.line)} className="stroke-fg" strokeWidth="3" />
        {p.full && (
          <path
            d={path([now, [end, p.y(1)]])}
            className="stroke-fg"
            strokeWidth="3"
            strokeDasharray="1 9"
          />
        )}
        <circle cx={now[0]} cy={now[1]} r="6" className="fill-fg" />
        <text x={now[0] + 12} y={now[1] + 24} className="fill-fg text-sm font-semibold">
          Today, {formatShare(p.last.share)}
        </text>
        {p.full && (
          <>
            <circle cx={end} cy={p.y(1)} r="8" className="fill-lamp stroke-fg" strokeWidth="2" />
            {room && (
              <text
                x={width - 2}
                y={p.y(1) + 28}
                textAnchor="end"
                className="fill-fg text-sm font-semibold"
              >
                {longDay(p.full)}
              </text>
            )}
          </>
        )}
        <text x="52" y="224" className="fill-fg-muted text-xs">
          {longDay(p.first.at)}
        </text>
        <text x={now[0]} y="224" textAnchor="middle" className="fill-fg-muted text-xs">
          {longDay(p.last.at)}
        </text>
      </svg>
    </div>
  );
}

const days = (n: number) => {
  if (n >= 365) return "Over a year";
  const whole = Math.round(n);
  return whole === 1 ? "1 day" : `${whole} days`;
};

/** How many days more it lasts if a project stops to grow, or Infinity. */
export function daysWithout(f: ForecastDiskResponse, p: GrowingProject): number {
  const each = Number(f.bytesEachDay);
  const known = f.days.length - 1;
  const left = Number(f.sizeBytes - f.usedBytes);
  const rest = each - Number(p.grewBytes) / Math.max(known, 1);
  return rest <= 0 ? Number.POSITIVE_INFINITY : left / rest - left / each;
}

const GB = 1024 ** 3;

/** What somebody can do about it, and how long that lasts. */
function Helps({
  f,
  me,
}: {
  f: ForecastDiskResponse;
  me: ReturnType<typeof useCurrentUser>["data"];
}) {
  const support = useInstallation().data?.features.includes(Feature.Support) ?? false;
  const each = Number(f.bytesEachDay);
  const most = f.projects[0];
  const button = `${buttonClasses()} min-w-32`;
  const helps: { id: string; days: string; what: string; why: string; do?: React.ReactNode }[] = [];
  if (f.backupsBytes > 0n) {
    helps.push({
      id: "backups",
      days: each > 0 ? days(Number(f.backupsBytes) / each) : "",
      what: "Keep the backups somewhere else",
      why: `They take ${formatBytes(f.backupsBytes)} on this disk, and would be lost together with it.`,
      do: can(me, Permission.SettingsManage) && (
        <Link to="/console/settings" hash="backups" className={button}>
          Choose a place
        </Link>
      ),
    });
  }
  if (most) {
    const longer = daysWithout(f, most);
    const left = most.limitBytes > most.usedBytes ? most.limitBytes - most.usedBytes : 0n;
    helps.push({
      id: "ask",
      days: each === 0 ? "" : longer === Number.POSITIVE_INFINITY ? "For good" : days(longer),
      what: most.customerName
        ? `Ask ${most.customerName} what they keep in ${most.project}`
        : `Look at what is in ${most.project}`,
      why: `It is ${formatBytes(most.grewBytes)} more than two weeks ago.${left > 0n ? ` It may have ${formatBytes(left)} more.` : ""}`,
      do:
        most.customerId && support && can(me, Permission.SupportAnswer) ? (
          <Link
            to="/console/support"
            search={{ to: most.customerId, about: most.accountId }}
            className={button}
          >
            Write to them
          </Link>
        ) : (
          can(me, Permission.HostingRead) && (
            <Link
              to="/panel/projects/$projectId/{-$section}/{-$item}/{-$part}"
              params={sectionParams(most.accountId, "files")}
              className={button}
            >
              Look at it
            </Link>
          )
        ),
    });
  }
  helps.push({
    id: "larger",
    days: each > 0 ? days((100 * GB) / each) : "",
    what: "Have a disk that is 100 GiB larger",
    why: "Your provider can make it larger. Most servers of a cloud take the new room when they restart.",
  });
  return (
    <Card title="What helps, and for how long">
      <ul className="divide-y divide-line">
        {helps.map((h) => (
          <li key={h.id} className="flex flex-wrap items-center gap-x-6 gap-y-2 py-3.5">
            <div className="w-28 shrink-0">
              {h.days && (
                <>
                  <p className="text-lg font-semibold tabular-nums">{h.days}</p>
                  {h.days !== "For good" && <p className="text-xs text-fg-muted">more</p>}
                </>
              )}
            </div>
            <div className="min-w-0 flex-[1_1_16rem]">
              <p className="font-semibold">{h.what}</p>
              <p className="text-sm text-fg-muted">{h.why}</p>
            </div>
            {h.do}
          </li>
        ))}
      </ul>
    </Card>
  );
}

/** How a disk fills up, what can be done about that, and who fills it (ADR-0076). */
export function DiskForecast({ nodeId, path: mount }: { nodeId: string; path: string }) {
  const me = useCurrentUser().data;
  const node = useQuery(NodeService.method.listNodes, { includeRemoved: true }).data?.nodes.find(
    (n) => n.id === nodeId,
  );
  const { data: f, error, isPending } = useForecast(nodeId, mount);
  const back = (
    <Link to="/console/servers/$serverId" params={{ serverId: nodeId }}>
      {node?.name ?? "The server"}
    </Link>
  );
  if (error) return <Notice tone="danger">{errorMessage(error)}</Notice>;
  if (isPending) return <p className="text-fg-muted">Loading…</p>;
  const server = node?.name ?? "The server";
  const what = mount === "/" ? server : `The disk ${mount} of ${server}`;
  const full = f.usedBytes >= f.sizeBytes;
  const title = full
    ? `${what} is full`
    : f.fullAt
      ? `${what} will be full around ${longDay(timestampDate(f.fullAt))}`
      : mount === "/"
        ? `The disk of ${server}`
        : what;
  return (
    <div className="flex flex-col gap-6">
      <PageHead title={title} back={back}>
        {full
          ? "Nothing more can be saved on it."
          : f.fullAt
            ? "If it goes on as in the last two weeks."
            : "It will not be full within two weeks, if it goes on as in the last two."}
      </PageHead>
      <Card
        title="Its disk"
        description={`${formatBytes(f.usedBytes)} of ${formatBytes(f.sizeBytes)} are used.${f.bytesEachDay > 0n ? ` ${formatBytes(f.bytesEachDay)} more each day.` : ""}`}
      >
        <DiskChart f={f} name={what} />
      </Card>
      <Helps f={f} me={me} />
      {f.projects.length > 0 && (
        <Card title="Who grew most in two weeks">
          <ul aria-label="Who grew most in two weeks" className="divide-y divide-line">
            {f.projects.map((p) => (
              <li key={p.accountId} className="flex items-center gap-x-6 py-3">
                <div className="min-w-0 flex-1">
                  <Link
                    to="/panel/projects/$projectId/{-$section}/{-$item}/{-$part}"
                    params={sectionParams(p.accountId, "files")}
                    className="font-semibold break-all underline-offset-4 hover:underline"
                  >
                    {p.project}
                  </Link>
                  <p className="text-sm text-fg-muted">{p.customerName || "Your own"}</p>
                </div>
                <div className="shrink-0 text-end">
                  <p className="font-semibold tabular-nums">+ {formatBytes(p.grewBytes)}</p>
                  <p className="text-sm text-fg-muted">
                    {formatBytes(p.usedBytes)}
                    {p.limitBytes > 0n && ` of ${formatBytes(p.limitBytes)}`}
                  </p>
                </div>
              </li>
            ))}
          </ul>
        </Card>
      )}
    </div>
  );
}
