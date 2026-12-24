// SPDX-License-Identifier: Apache-2.0

import { type PointerEvent, type ReactNode, useEffect, useId, useRef, useState } from "react";
import { cx } from "./cx.ts";
import { momentLabel, niceMax, tickLabel, timeTicks } from "./scale.ts";

/** One line of a chart. */
export interface ChartSeries {
  name: string;
}

/** What was measured in one step: a value for each series, in their order. */
export interface ChartPoint {
  /** The beginning of the step, in milliseconds since 1970. */
  at: number;
  values: readonly (number | undefined)[];
}

const strokes = ["stroke-chart-1", "stroke-chart-2", "stroke-chart-3"];
const fills = ["fill-chart-1", "fill-chart-2", "fill-chart-3"];
const swatches = ["bg-chart-1", "bg-chart-2", "bg-chart-3"];

const height = 150;
const margin = { top: 10, bottom: 22, start: 4, end: 8 };

/**
 * Values over time, as up to three lines on one axis that begins at 0. Steps
 * that were not measured are gaps. Pointing at the plot, or moving through it
 * with the arrow keys, shows the values of a moment, and a table has them all.
 */
export function LineChart({
  title,
  description,
  series,
  points,
  from,
  until,
  step,
  format = String,
  max,
  base,
  limit,
  empty = "Nothing was measured in this time.",
}: {
  title: string;
  description?: ReactNode;
  series: readonly ChartSeries[];
  /** Oldest first. */
  points: readonly ChartPoint[];
  /** The time that the chart covers, and the length of a step, in milliseconds. */
  from: number;
  until: number;
  step: number;
  /** Writes a value with its unit, such as "4.2 GB". */
  format?: (value: number) => string;
  /** The end of the axis; without it, it follows the values. */
  max?: number;
  /** 1024 for values that are written in KiB, MiB and so on. */
  base?: 1000 | 1024;
  /** A value to compare with, such as an allowance, drawn across the plot. */
  limit?: { name: string; value: number };
  empty?: ReactNode;
}) {
  const id = useId();
  const [plot, width] = useWidth(560);
  const [chosen, setChosen] = useState<number>();
  const highest = Math.max(0, ...points.flatMap((p) => p.values.map((v) => v ?? 0)));
  const top = max ?? niceMax(Math.max(highest, limit?.value ?? 0), base);
  const inner = Math.max(width - margin.start - margin.end, 1);
  const x = (at: number) =>
    margin.start + (Math.min(Math.max(at - from, 0), until - from) / (until - from)) * inner;
  const y = (v: number) =>
    margin.top + (1 - Math.min(v / top, 1)) * (height - margin.top - margin.bottom);
  const current = chosen === undefined ? undefined : points[Math.min(chosen, points.length - 1)];
  const named = series.length > 1;
  // Those at the edges have no room for their label.
  const ticks = timeTicks(from, until, Math.max(Math.floor(width / 90), 2)).filter(
    (at) => x(at) > 30 && x(at) < width - 30,
  );

  function point(e: PointerEvent<HTMLDivElement>) {
    const box = e.currentTarget.getBoundingClientRect();
    const at = from + ((e.clientX - box.left - margin.start) / inner) * (until - from);
    let best = 0;
    points.forEach((p, i) => {
      if (Math.abs(p.at - at) < Math.abs((points[best] as ChartPoint).at - at)) best = i;
    });
    setChosen(best);
  }

  return (
    <figure aria-labelledby={`${id}-title`} className="flex min-w-0 flex-col gap-2">
      {/* As tall as with a legend, so that the plots of a row line up. */}
      <figcaption className="flex min-h-10 flex-col gap-1">
        <h3 id={`${id}-title`} className="text-sm font-medium">
          {title}
        </h3>
        {description && <div className="text-xs text-fg-muted">{description}</div>}
        {named && (
          <ul className="flex flex-wrap gap-x-4 gap-y-1 text-xs text-fg-muted">
            {series.map((s, i) => (
              <li key={s.name} className="flex items-center gap-1.5">
                <span aria-hidden className={cx("h-0.5 w-3.5 rounded-full", swatches[i])} />
                {s.name}
              </li>
            ))}
          </ul>
        )}
      </figcaption>
      {points.length === 0 ? (
        <p
          className="flex items-center justify-center rounded-lg border border-line border-dashed px-3 text-center text-sm text-fg-muted"
          style={{ height }}
        >
          {empty}
        </p>
      ) : (
        <div
          ref={plot}
          className="relative rounded-md has-focus-visible:outline-2 has-focus-visible:outline-focus has-focus-visible:outline-offset-2"
          onPointerMove={point}
          onPointerDown={point}
          onPointerLeave={() => setChosen(undefined)}
        >
          <svg aria-hidden width="100%" height={height} className="block overflow-visible">
            {[0, 0.5, 1].map((share) => (
              <g key={share}>
                <line
                  x1={margin.start}
                  x2={width - margin.end}
                  y1={y(share * top)}
                  y2={y(share * top)}
                  className="stroke-line"
                />
                <text
                  x={margin.start}
                  y={y(share * top) - 3}
                  className="fill-fg-muted text-[11px] tabular-nums"
                >
                  {share > 0 && format(share * top)}
                </text>
              </g>
            ))}
            {ticks.map((at) => (
              <text
                key={at}
                x={x(at)}
                y={height - 6}
                textAnchor="middle"
                className="fill-fg-muted text-[11px] tabular-nums"
              >
                {tickLabel(at)}
              </text>
            ))}
            {!named && <path d={area(points, step, x, y)} className={cx(fills[0], "opacity-10")} />}
            {limit && (
              <line
                x1={margin.start}
                x2={width - margin.end}
                y1={y(limit.value)}
                y2={y(limit.value)}
                strokeWidth={1.5}
                strokeDasharray="6 4"
                className="stroke-fg-muted"
              />
            )}
            {limit && (
              <text
                x={width - margin.end}
                y={y(limit.value) + (y(limit.value) < 24 ? 13 : -4)}
                textAnchor="end"
                className="fill-fg-muted text-[11px]"
              >
                {limit.name}: {format(limit.value)}
              </text>
            )}
            {series.map((s, i) => (
              <path
                key={s.name}
                d={lines(points, i, step, x, y)}
                fill="none"
                strokeWidth={2}
                strokeLinecap="round"
                strokeLinejoin="round"
                className={strokes[i]}
              />
            ))}
            {current && (
              <g>
                <line
                  x1={x(current.at)}
                  x2={x(current.at)}
                  y1={margin.top}
                  y2={height - margin.bottom}
                  className="stroke-line-strong"
                />
                {current.values.map(
                  (v, i) =>
                    v !== undefined && (
                      <circle
                        key={series[i]?.name}
                        cx={x(current.at)}
                        cy={y(v)}
                        r={4}
                        strokeWidth={2}
                        className={cx("stroke-surface", fills[i])}
                      />
                    ),
                )}
              </g>
            )}
          </svg>
          <input
            type="range"
            aria-label={`${title}, moment by moment`}
            aria-valuetext={current ? sentence(current, series, format) : "No moment chosen"}
            min={0}
            max={points.length - 1}
            value={chosen ?? points.length - 1}
            onFocus={() => setChosen((c) => c ?? points.length - 1)}
            onBlur={() => setChosen(undefined)}
            onChange={(e) => setChosen(Number(e.target.value))}
            className="pointer-events-none absolute inset-0 h-full w-full opacity-0"
          />
          {current && (
            <div
              aria-hidden
              className="pointer-events-none absolute top-0 z-10 rounded-md border border-line bg-raised px-2.5 py-1.5 text-xs shadow-md"
              style={
                x(current.at) > width / 2
                  ? { right: width - x(current.at) + 10 }
                  : { left: x(current.at) + 10 }
              }
            >
              <p className="whitespace-nowrap text-fg-muted">{momentLabel(current.at)}</p>
              {series.map((s, i) => (
                <p key={s.name} className="flex items-center gap-1.5 whitespace-nowrap">
                  <span className={cx("h-0.5 w-3 rounded-full", swatches[i])} />
                  <strong className="font-semibold tabular-nums">
                    {written(current.values[i], format)}
                  </strong>
                  {named && <span className="text-fg-muted">{s.name}</span>}
                </p>
              ))}
            </div>
          )}
        </div>
      )}
      {points.length > 0 && (
        <AsTable title={title} series={series} points={points} format={format} limit={limit} />
      )}
    </figure>
  );
}

/** The same values as a table, newest first. It is made only when opened. */
function AsTable({
  title,
  series,
  points,
  format,
  limit,
}: {
  title: string;
  series: readonly ChartSeries[];
  points: readonly ChartPoint[];
  format: (value: number) => string;
  limit?: { name: string; value: number };
}) {
  const [open, setOpen] = useState(false);
  return (
    <details className="text-xs" onToggle={(e) => setOpen(e.currentTarget.open)}>
      <summary className="w-fit cursor-pointer rounded text-fg-muted underline-offset-4 hover:underline">
        As a table<span className="sr-only">: {title}</span>
      </summary>
      {open && (
        <section
          aria-label={`${title}, table`}
          // biome-ignore lint/a11y/noNoninteractiveTabindex: a part that scrolls must be reachable by keyboard
          tabIndex={0}
          className="mt-2 max-h-56 overflow-auto rounded-md border border-line"
        >
          <table className="w-full text-start tabular-nums">
            <caption className="sr-only">
              {title}
              {limit && `. ${limit.name}: ${format(limit.value)}`}
            </caption>
            <thead className="sticky top-0 bg-surface text-fg-muted">
              <tr>
                <th scope="col" className="px-2.5 py-1.5 text-start font-medium">
                  From
                </th>
                {series.map((s) => (
                  <th key={s.name} scope="col" className="px-2.5 py-1.5 text-end font-medium">
                    {s.name}
                  </th>
                ))}
              </tr>
            </thead>
            <tbody>
              {points.toReversed().map((p) => (
                <tr key={p.at} className="border-line border-t">
                  <th scope="row" className="px-2.5 py-1 text-start font-normal whitespace-nowrap">
                    {momentLabel(p.at)}
                  </th>
                  {series.map((s, i) => (
                    <td key={s.name} className="px-2.5 py-1 text-end whitespace-nowrap">
                      {written(p.values[i], format)}
                    </td>
                  ))}
                </tr>
              ))}
            </tbody>
          </table>
        </section>
      )}
    </details>
  );
}

function written(v: number | undefined, format: (value: number) => string): string {
  return v === undefined ? "–" : format(v);
}

/** A moment's values for people who hear them. */
function sentence(
  p: ChartPoint,
  series: readonly ChartSeries[],
  format: (value: number) => string,
): string {
  const values = series.map((s, i) => `${s.name} ${written(p.values[i], format)}`);
  return `${momentLabel(p.at)}: ${values.join(", ")}`;
}

/** Points that follow each other without a gap, each with a value. */
function runs(points: readonly ChartPoint[], i: number, step: number): [number, number][][] {
  const out: [number, number][][] = [];
  let last = Number.NEGATIVE_INFINITY;
  for (const p of points) {
    const v = p.values[i];
    if (v === undefined) continue;
    if (p.at - last > step * 1.5) out.push([]);
    out[out.length - 1]?.push([p.at, v]);
    last = p.at;
  }
  return out;
}

type Place = (v: number) => number;

const at = (n: number) => n.toFixed(1);

function lines(points: readonly ChartPoint[], i: number, step: number, x: Place, y: Place): string {
  return runs(points, i, step)
    .map((run) => {
      const d = `M${run.map(([t, v]) => `${at(x(t))},${at(y(v))}`).join("L")}`;
      // A point alone is a dot: a line of no length with round ends.
      return run.length === 1 ? `${d}h0.01` : d;
    })
    .join("");
}

function area(points: readonly ChartPoint[], step: number, x: Place, y: Place): string {
  return runs(points, 0, step)
    .filter((run) => run.length > 1)
    .map((run) => {
      const first = run[0] as [number, number];
      const last = run[run.length - 1] as [number, number];
      const line = run.map(([t, v]) => `${at(x(t))},${at(y(v))}`).join("L");
      return `M${line}L${at(x(last[0]))},${at(y(0))}L${at(x(first[0]))},${at(y(0))}Z`;
    })
    .join("");
}

/** The width of an element, and before it is known, a guess. */
function useWidth(guess: number) {
  const ref = useRef<HTMLDivElement>(null);
  const [width, setWidth] = useState(guess);
  const there = ref.current !== null;
  // biome-ignore lint/correctness/useExhaustiveDependencies: the element comes and goes with the points
  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    const measure = () => {
      if (el.clientWidth > 0) setWidth(el.clientWidth);
    };
    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(el);
    return () => observer.disconnect();
  }, [there]);
  return [ref, width] as const;
}
