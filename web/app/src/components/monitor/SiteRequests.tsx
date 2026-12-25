// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { MonitorService, type SitePoint, type SiteTraffic } from "@innkeeper/api";
import { Card, LineChart, Notice } from "@innkeeper/ui";
import { keepPreviousData } from "@tanstack/react-query";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import {
  chartWindow,
  formatCached,
  formatFailed,
  formatMilliseconds,
  formatRate,
  formatShare,
  formatSpeed,
  formatTypical,
  measuredEvery,
  milliseconds,
  moment,
  type RangeName,
  rangeOf,
} from "../../lib/monitor.ts";
import { SiteSignIns } from "../guard/SiteSignIns.tsx";
import { RangePicker } from "./RangePicker.tsx";
import { SiteWatch } from "./SiteWatch.tsx";

/** What the visitors of a project's sites got (ADR-0029). */
export function SiteRequests({ projectId, canManage }: { projectId: string; canManage: boolean }) {
  const [range, setRange] = useState<RangeName>("day");
  const [chosen, setChosen] = useState<string>();
  const { data, error, isPlaceholderData } = useQuery(
    MonitorService.method.listSiteTraffic,
    { accountId: projectId, range: rangeOf(range) },
    { refetchInterval: measuredEvery, placeholderData: keepPreviousData },
  );
  const sites = data?.sites ?? [];
  // The one with most requests, until another one is chosen.
  const busiest = sites.reduce<SiteTraffic | undefined>(
    (a, b) => (a && a.requests >= b.requests ? a : b),
    undefined,
  );
  const shown = sites.find((s) => s.siteId === chosen) ?? busiest;
  // A project without sites has no use for the card.
  if (!error && sites.length === 0) return null;
  return (
    <Card
      title="Requests"
      description="What the edge answered to the visitors of your sites. It counts, and keeps nothing about who they were."
      actions={<RangePicker value={range} onChange={setRange} />}
    >
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {shown && (
        <div className="flex flex-col gap-6">
          <SiteTable
            sites={sites}
            shown={shown.siteId}
            onShow={setChosen}
            fading={isPlaceholderData}
          />
          <SiteCharts site={shown} range={range} />
          <SiteWatch key={shown.siteId} site={shown} canManage={canManage} />
          <SiteSignIns
            key={`${shown.siteId} sign-ins`}
            siteId={shown.siteId}
            canManage={canManage}
          />
        </div>
      )}
    </Card>
  );
}

function SiteTable({
  sites,
  shown,
  onShow,
  fading,
}: {
  sites: SiteTraffic[];
  shown: string;
  onShow: (siteId: string) => void;
  fading: boolean;
}) {
  const number = "px-3 py-2 text-end tabular-nums";
  // Only a project that uses the page cache has a use for the column.
  const cached = sites.some((s) => s.fromCache > 0n);
  return (
    <div className="overflow-x-auto">
      <table className={`w-full text-sm ${fading ? "opacity-60" : ""}`}>
        <caption className="sr-only">Requests to each site</caption>
        <thead className="text-fg-muted">
          <tr>
            <th scope="col" className="py-2 pe-3 text-start font-medium">
              Site
            </th>
            <th scope="col" className="px-3 py-2 text-end font-medium">
              Requests
            </th>
            <th scope="col" className="px-3 py-2 text-end font-medium">
              Failed
            </th>
            <th scope="col" className="px-3 py-2 text-end font-medium">
              Typical time
            </th>
            {cached && (
              <th scope="col" className="px-3 py-2 text-end font-medium">
                From the cache
              </th>
            )}
          </tr>
        </thead>
        <tbody>
          {sites.map((s) => (
            <tr key={s.siteId} className="border-line border-t">
              <th scope="row" className="py-1 pe-3 text-start font-normal">
                <button
                  type="button"
                  aria-pressed={s.siteId === shown}
                  onClick={() => onShow(s.siteId)}
                  className="rounded-md px-2 py-1 text-start underline-offset-4 hover:underline aria-pressed:bg-canvas aria-pressed:font-medium"
                >
                  {s.name}
                </button>
              </th>
              <td className={number}>{s.requests.toLocaleString()}</td>
              <td className={`${number} ${s.failed > 0n ? "font-medium text-danger-fg" : ""}`}>
                {formatFailed(s.failed, s.requests)}
              </td>
              <td className={number}>{formatTypical(milliseconds(s.typicalTime))}</td>
              {cached && <td className={number}>{formatCached(s.fromCache, s.requests)}</td>}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

function SiteCharts({ site, range }: { site: SiteTraffic; range: RangeName }) {
  const { data, error, isPlaceholderData } = useQuery(
    MonitorService.method.getSiteTraffic,
    { siteId: site.siteId, range: rangeOf(range) },
    { refetchInterval: measuredEvery, placeholderData: keepPreviousData },
  );
  if (error) return <Notice tone="danger">{errorMessage(error)}</Notice>;
  if (!data) return <p className="text-fg-muted">Loading…</p>;
  const w = chartWindow(data.window);
  const cached = data.points.some((p) => p.fromCache > 0);
  const at = (value: (p: SitePoint) => (number | undefined)[]) =>
    data.points.map((p) => ({ at: moment(p.at), values: value(p) }));
  return (
    <section
      aria-label={`Requests to ${site.name}`}
      aria-busy={isPlaceholderData}
      className={`grid gap-x-8 gap-y-7 md:grid-cols-2 lg:grid-cols-3 ${isPlaceholderData ? "opacity-60" : ""}`}
    >
      <LineChart
        title={`${site.name}: requests a minute`}
        series={[{ name: "Answered" }, { name: "Not found or refused" }, { name: "Failed" }]}
        points={at((p) => [p.answered + p.redirected, p.refused, p.failed])}
        format={formatRate}
        {...w}
      />
      <LineChart
        title={`${site.name}: time until the answer`}
        series={[{ name: "Half of them within" }, { name: "95 in 100 within" }]}
        points={at((p) => [milliseconds(p.typicalTime), milliseconds(p.slowTime)])}
        format={formatMilliseconds}
        {...w}
      />
      <LineChart
        title={`${site.name}: sent`}
        series={[{ name: "Sent" }]}
        points={at((p) => [Number(p.sent)])}
        format={formatSpeed}
        base={1024}
        {...w}
      />
      {cached && (
        <LineChart
          title={`${site.name}: from the page cache`}
          series={[{ name: "Of all requests" }]}
          points={at((p) => {
            const all = p.answered + p.redirected + p.refused + p.failed;
            return [all > 0 ? p.fromCache / all : undefined];
          })}
          format={formatShare}
          {...w}
        />
      )}
    </section>
  );
}
