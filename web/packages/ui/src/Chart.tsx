// SPDX-License-Identifier: Apache-2.0

import { type PointerEvent, type ReactNode, useEffect, useId, useState } from "react";
import { cx } from "./cx.ts";
import { Heading } from "./Heading.tsx";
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
  aside,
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
  /** A word beside the title, such as the most that there was. */
  aside?: ReactNode;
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
        <div className="flex flex-wrap items-baseline justify-between gap-x-3">
          <Heading id={`${id}-title`} className="text-sm font-medium">
            {title}
          </Heading>
          {aside && <span className="text-sm text-fg-muted tabular-nums">{aside}</span>}
        </div>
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
        <AsTable
          title={title}
          head="From"
          heads={series.map((s) => s.name)}
          rows={() =>
            points.toReversed().map((p) => ({ label: momentLabel(p.at), values: p.values }))
          }
          format={format}
          limit={limit}
        />
      )}
    </figure>
  );
}

/** The same values as a table. It is made only when opened. */
function AsTable({
  title,
  head,
  heads,
  rows,
  format,
  limit,
}: {
  title: string;
  /** What the first column has. */
  head: string;
  heads: readonly string[];
  rows: () => { label: string; values: readonly (number | undefined)[] }[];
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
                  {head}
                </th>
                {heads.map((h) => (
                  <th key={h} scope="col" className="px-2.5 py-1.5 text-end font-medium">
                    {h}
                  </th>
                ))}
              </tr>
            </thead>
            <tbody>
              {rows().map((r) => (
                <tr key={r.label} className="border-line border-t">
                  <th scope="row" className="px-2.5 py-1 text-start font-normal whitespace-nowrap">
                    {r.label}
                  </th>
                  {heads.map((h, i) => (
                    <td key={h} className="px-2.5 py-1 text-end whitespace-nowrap">
                      {written(r.values[i], format)}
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

/** One column of a chart: a value from 0 on, or none if it is not known. */
export interface ChartColumn {
  /** In full, such as "December 2026". */
  label: string;
  /** For the axis, such as "Dec". */
  short: string;
  value?: number;
}

/**
 * How much there was in each of some months, as columns that begin at 0. What is
 * not known has no column. Pointing at one, or moving through them with the arrow
 * keys, shows its value, and a table has them all.
 */
export function ColumnChart({
  title,
  description,
  head,
  name,
  columns,
  format = String,
  empty = "There is nothing to show yet.",
  toNow = false,
}: {
  title: string;
  description?: ReactNode;
  /** What a column stands for, such as "Month", and what is counted. */
  head: string;
  name: string;
  columns: readonly ChartColumn[];
  /** Writes a value with its unit, such as "€420.00". */
  format?: (value: number) => string;
  empty?: ReactNode;
  /**
   * The last column is how it is now, and the others lead to it: they are pale, and the first one and the last have
   * their values above them. What the chart is about stands above it already.
   */
  toNow?: boolean;
}) {
  const id = useId();
  const [plot, width] = useWidth(560);
  const [chosen, setChosen] = useState<number>();
  const firstKnown = columns.findIndex((c) => c.value !== undefined);
  const ends = toNow ? [...new Set([firstKnown, columns.length - 1])] : [];
  const highest = Math.max(0, ...columns.map((c) => c.value ?? 0));
  // Without lines to read from, the highest column has all of the room.
  const top = toNow ? highest || 1 : niceMax(highest);
  const tall = toNow ? 190 : height;
  const slot = Math.max(width - margin.start - margin.end, 1) / Math.max(columns.length, 1);
  const wide = Math.min(toNow ? 44 : 24, Math.max(slot - (toNow ? 10 : 2), 1));
  const middle = (i: number) => margin.start + (i + 0.5) * slot;
  const floor = tall - margin.bottom;
  const ceiling = toNow ? 22 : margin.top;
  const y = (v: number) => ceiling + (1 - v / top) * (floor - ceiling);
  const every = Math.max(Math.ceil(40 / slot), 1);
  const current = chosen === undefined ? undefined : columns[chosen];

  function point(e: PointerEvent<HTMLDivElement>) {
    const box = e.currentTarget.getBoundingClientRect();
    const i = Math.floor((e.clientX - box.left - margin.start) / slot);
    setChosen(Math.min(Math.max(i, 0), columns.length - 1));
  }

  return (
    <figure aria-labelledby={`${id}-title`} className="flex min-w-0 flex-col gap-2">
      <figcaption className="flex flex-col gap-1">
        <Heading id={`${id}-title`} className={toNow ? "sr-only" : "text-sm font-medium"}>
          {title}
        </Heading>
        {description && <div className="text-xs text-fg-muted">{description}</div>}
      </figcaption>
      {columns.every((c) => c.value === undefined) ? (
        <p
          className="flex items-center justify-center rounded-lg border border-line border-dashed px-3 text-center text-sm text-fg-muted"
          style={{ height }}
        >
          {empty}
        </p>
      ) : (
        <>
          <div
            ref={plot}
            className="relative rounded-md has-focus-visible:outline-2 has-focus-visible:outline-focus has-focus-visible:outline-offset-2"
            onPointerMove={point}
            onPointerDown={point}
            onPointerLeave={() => setChosen(undefined)}
          >
            <svg aria-hidden width="100%" height={tall} className="block overflow-visible">
              {(toNow ? [0] : [0, 0.5, 1]).map((share) => (
                <line
                  key={share}
                  x1={margin.start}
                  x2={width - margin.end}
                  y1={y(share * top)}
                  y2={y(share * top)}
                  className="stroke-line"
                />
              ))}
              {columns.map((c, i) => (
                <g key={c.label}>
                  {c.value !== undefined && c.value > 0 && (
                    <path
                      d={column(middle(i) - wide / 2, y(c.value), wide, floor)}
                      className={cx(
                        !toNow
                          ? fills[0]
                          : i === columns.length - 1 || i === chosen
                            ? "fill-primary"
                            : "fill-chart-quiet",
                        !toNow && chosen !== undefined && chosen !== i && "opacity-60",
                      )}
                    />
                  )}
                  {(columns.length - 1 - i) % every === 0 && (
                    <text
                      x={middle(i)}
                      y={tall - 6}
                      textAnchor="middle"
                      className="fill-fg-muted text-[11px]"
                    >
                      {c.short}
                    </text>
                  )}
                </g>
              ))}
              {/* Over the columns, with the colour of the page around the words. */}
              {ends.map((i) => (
                <text
                  key={i}
                  x={middle(i)}
                  y={y(columns[i]?.value ?? 0) - 6}
                  textAnchor={i === 0 ? "start" : i === columns.length - 1 ? "end" : "middle"}
                  dx={i === 0 ? -wide / 2 : i === columns.length - 1 ? wide / 2 : 0}
                  className="fill-fg text-xs font-semibold tabular-nums"
                >
                  {written(columns[i]?.value, format)}
                </text>
              ))}
              {(toNow ? [] : [0.5, 1]).map((share) => (
                <text
                  key={share}
                  x={margin.start}
                  y={y(share * top) - 3}
                  strokeWidth={3}
                  paintOrder="stroke"
                  className="fill-fg-muted stroke-surface text-[11px] tabular-nums"
                >
                  {format(share * top)}
                </text>
              ))}
            </svg>
            <input
              type="range"
              aria-label={`${title}, one after the other`}
              aria-valuetext={
                current ? `${current.label}: ${written(current.value, format)}` : "None chosen"
              }
              min={0}
              max={columns.length - 1}
              value={chosen ?? columns.length - 1}
              onFocus={() => setChosen((c) => c ?? columns.length - 1)}
              onBlur={() => setChosen(undefined)}
              onChange={(e) => setChosen(Number(e.target.value))}
              className="pointer-events-none absolute inset-0 h-full w-full opacity-0"
            />
            {current && chosen !== undefined && (
              <div
                aria-hidden
                className="pointer-events-none absolute top-0 z-10 rounded-md border border-line bg-raised px-2.5 py-1.5 text-xs shadow-md"
                style={
                  middle(chosen) > width / 2
                    ? { right: width - middle(chosen) + wide / 2 + 6 }
                    : { left: middle(chosen) + wide / 2 + 6 }
                }
              >
                <p className="whitespace-nowrap text-fg-muted">{current.label}</p>
                <strong className="font-semibold tabular-nums">
                  {written(current.value, format)}
                </strong>
              </div>
            )}
          </div>
          <AsTable
            title={title}
            head={head}
            heads={[name]}
            rows={() => columns.map((c) => ({ label: c.label, values: [c.value] }))}
            format={format}
          />
        </>
      )}
    </figure>
  );
}

/** A column that stands on the floor, with round corners at its upper end. */
function column(left: number, upper: number, wide: number, floor: number): string {
  const r = Math.min(4, wide / 2, floor - upper);
  return `M${at(left)},${at(floor)}V${at(upper + r)}q0,${at(-r)} ${at(r)},${at(-r)}h${at(wide - 2 * r)}q${at(r)},0 ${at(r)},${at(r)}V${at(floor)}Z`;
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

/**
 * The width of an element, and before it is known, a guess. The element comes
 * and goes with the points, so it is state: a ref would change unnoticed.
 */
export function useWidth(guess: number) {
  const [el, setEl] = useState<HTMLDivElement | null>(null);
  const [width, setWidth] = useState(guess);
  useEffect(() => {
    if (!el) return;
    const measure = () => {
      if (el.clientWidth > 0) setWidth(el.clientWidth);
    };
    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(el);
    return () => observer.disconnect();
  }, [el]);
  return [setEl, width] as const;
}
