// SPDX-License-Identifier: AGPL-3.0-only

import { type Timestamp, timestampDate } from "@bufbuild/protobuf/wkt";
import {
  type Site,
  type WordPress,
  type WordPressHole,
  WordPressHoleGrade,
  WordPressTriedKind,
} from "@innkeeper/api";
import { Button, Dialog, DialogClose, Notice } from "@innkeeper/ui";
import type { ReactNode } from "react";
import {
  type HolePart,
  holeLink,
  holeText,
  partsWithHoles,
  whatCloses,
  worstText,
} from "../../lib/holes.ts";

/** What is done about the holes of a part. */
export interface ClosesHoles {
  busy: boolean;
  /** Updates it, tried on a copy first. */
  onUpdate: (part: HolePart) => void;
  onTurnOff: (part: HolePart) => void;
}

interface Props {
  site: Site;
  wp: WordPress;
  /** Not set for who may only look. */
  act?: ClosesHoles;
}

/** The holes that anybody can use in a site's WordPress (ADR-0089), each with the button that closes it. */
export function WorstHoles({ site, wp, act }: Props) {
  return partsWithHoles(wp)
    .filter((p) => p.holes.grade === WordPressHoleGrade.NOW)
    .map((p) => (
      <Notice
        key={p.id}
        tone="danger"
        title={`${p.title} ${p.version} has a hole that anybody can use`}
      >
        <div className="flex flex-col items-start gap-2.5">
          <p className="break-words">
            {worstText(p.holes)} {whatCloses(p)}
          </p>
          {act && <Closes site={site} part={p} act={act} />}
          <Which part={p} />
        </div>
      </Notice>
    ));
}

/** All others, in a list to unfold; or that none is known. */
export function OtherHoles({ site, wp, act }: Props) {
  const parts = partsWithHoles(wp);
  const others = parts.filter((p) => p.holes.grade !== WordPressHoleGrade.NOW);
  if (!wp.holesKnownAt) return null;
  if (parts.length === 0)
    return <p className="text-fg-muted">No known holes. {asOf(wp.holesKnownAt)}</p>;
  if (others.length === 0) return null;
  return (
    <details>
      <summary className="w-fit cursor-pointer rounded-sm font-medium focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-focus">
        {others.length === 1
          ? `A known hole in ${others[0]?.title}`
          : `Known holes in ${others.length} ${others.length < parts.length ? "others" : "parts of it"}`}
      </summary>
      <ul
        aria-label={`Known holes of ${site.name}`}
        className="mt-3 divide-y divide-line border-t border-line"
      >
        {others.map((p) => (
          <li key={p.id} className="flex flex-wrap items-start justify-between gap-3 py-3">
            <div className="min-w-0 flex-[1_1_16rem]">
              <p className="font-medium [overflow-wrap:anywhere]">
                {p.title} {p.version}
                {p.off && <span className="font-normal text-fg-muted">, turned off</span>}
              </p>
              <p className="text-fg-muted">
                {worstText(p.holes)} {whatCloses(p)}
              </p>
              <Which part={p} />
            </div>
            {act && <Closes site={site} part={p} act={act} />}
          </li>
        ))}
      </ul>
      <p className="mt-2 text-xs text-fg-muted">
        Not everybody can use these, or they do little. {asOf(wp.holesKnownAt)}
      </p>
    </details>
  );
}

const asOf = (at: Timestamp): ReactNode =>
  `As of ${timestampDate(at).toLocaleDateString("en-GB", { day: "numeric", month: "long" })}, by the public list of holes.`;

/** The holes one by one, for those who want to read more. */
function Which({ part }: { part: HolePart }) {
  const known = part.holes.holes.filter((h) => h.cve);
  const [first, ...more] = known;
  if (!first) return null;
  if (more.length === 0)
    return (
      <p>
        <More hole={first} />
      </p>
    );
  return (
    <details className="mt-1">
      <summary className="w-fit cursor-pointer rounded-sm underline underline-offset-4 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-focus">
        All {known.length} of {part.title}
      </summary>
      <ul aria-label={`Holes in ${part.title}`} className="mt-1.5 flex flex-col gap-1.5">
        {known.map((h) => (
          <li key={h.cve}>
            {holeText(h)} <More hole={h} />
          </li>
        ))}
      </ul>
    </details>
  );
}

const More = ({ hole }: { hole: WordPressHole }) => (
  <>
    <a
      href={holeLink(hole)}
      target="_blank"
      rel="noopener noreferrer"
      className="whitespace-nowrap underline underline-offset-4"
    >
      {hole.cve}
    </a>
    {hole.points > 0 && `, ${hole.points.toFixed(1)} of 10`}
  </>
);

/** The button that closes the holes of a part: the update that closes them all, or turning it off. */
function Closes({ site, part, act }: { site: Site; part: HolePart; act: ClosesHoles }) {
  const many = part.holes.holes.length > 1;
  if (part.newVersion && part.holes.updateCloses)
    return (
      <Button
        busy={act.busy}
        aria-label={`Close ${many ? "them" : "it"}: ${part.title} on ${site.name}`}
        onClick={() => act.onUpdate(part)}
      >
        Close {many ? "them" : "it"}
      </Button>
    );
  if (part.kind !== WordPressTriedKind.PLUGIN || part.off) return null;
  return (
    <Dialog
      title={`Turn ${part.title} off?`}
      description={`What it does on ${site.name} stops at once.`}
      trigger={
        <Button busy={act.busy} aria-label={`Turn it off: ${part.title} on ${site.name}`}>
          Turn it off…
        </Button>
      }
      footer={
        <>
          <DialogClose asChild>
            <Button>Cancel</Button>
          </DialogClose>
          <DialogClose asChild>
            <Button variant="danger" onClick={() => act.onTurnOff(part)}>
              Turn it off
            </Button>
          </DialogClose>
        </>
      }
    >
      <p>
        No update closes the hole yet. Turned off, nearly all holes of a plugin are closed. Its
        files and its settings stay, so you can turn it on again in WordPress. The server keeps the
        site as it is now for 7 days, and puts it back if it does not work without the plugin.
      </p>
    </Dialog>
  );
}
