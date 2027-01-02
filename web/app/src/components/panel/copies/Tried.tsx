// SPDX-License-Identifier: AGPL-3.0-only

import { timestampDate } from "@bufbuild/protobuf/wkt";
import { type Site, type WordPressTry, WordPressTryState } from "@innkeeper/api";
import { Button, Notice, Spinner } from "@innkeeper/ui";
import { Check, Circle } from "lucide-react";
import { type ReactNode, useId } from "react";
import { atWhen } from "../../../lib/glance.ts";
import { describeTry, heldIn, madeIn, trySteps, whyHeld } from "../../../lib/tried.ts";

/** Updates that are being tried on a copy (ADR-0088): how far that is, and a way to stop it. */
export function TryGoesOn({
  site,
  last,
  canManage,
  busy,
  onStop,
}: {
  site: Site;
  last: WordPressTry;
  canManage: boolean;
  busy: boolean;
  onStop: () => void;
}) {
  const id = useId();
  const { at, steps } = trySteps(last, site.name);
  return (
    <div className="flex flex-col gap-4">
      <div>
        <h2 id={id} className="text-lg font-semibold">
          The updates are being tried
        </h2>
        <p className="text-fg-muted">
          {site.name} works as always meanwhile. You can go on with something else.
        </p>
      </div>
      <ol aria-labelledby={id} className="flex flex-col gap-2.5">
        {steps.map((step, i) => (
          <li key={step} className="flex gap-3" aria-current={i === at ? "step" : undefined}>
            <span className="mt-0.5 flex size-4 shrink-0 items-center justify-center">
              {i < at ? (
                <Check aria-label="Done:" size={16} className="text-success-fg" />
              ) : i === at ? (
                <Spinner size={16} />
              ) : (
                <Circle aria-hidden size={12} className="text-fg-muted" />
              )}
            </span>
            <span className={i === at ? "font-medium" : "text-fg-muted"}>
              {step}
              {i === at && last.message && (
                <span role="status" className="block font-normal text-fg-muted">
                  {last.message}
                </span>
              )}
            </span>
          </li>
        ))}
      </ol>
      {canManage && last.state !== WordPressTryState.UPDATING && (
        <div>
          <Button busy={busy} aria-label={`Stop trying updates of ${site.name}`} onClick={onStop}>
            Stop trying
          </Button>
        </div>
      )}
    </div>
  );
}

/** What came of the last try: what is on the site, what stayed out and why, and what was looked at. */
export function TriedLast({
  site,
  last,
  children,
}: {
  site: Site;
  last: WordPressTry;
  /** What one can do about it. */
  children?: ReactNode;
}) {
  const { tone, title } = describeTry(last, site.name);
  const made = madeIn(last);
  const held = heldIn(last);
  const looked = last.pages.filter((p) => !p.failedBefore);
  return (
    <Notice tone={tone} title={title}>
      <div className="flex flex-col gap-2.5">
        {last.message && <p className="break-words">{last.message}</p>}
        {made.length > 0 && (
          <p>
            Updated: {made.map((u) => `${u.title} ${u.from} to ${u.to}`).join(", ")}
            {last.endedAt && `, ${atWhen(timestampDate(last.endedAt))}`}.
          </p>
        )}
        {held.length > 0 && (
          <ul aria-label="Updates that stayed out" className="flex flex-col gap-2">
            {held.map((u) => (
              <li key={`${u.kind} ${u.name}`}>
                <span className="font-medium">
                  {u.title} {u.to}
                </span>
                {whyHeld(u).map((why) => (
                  <span key={why} className="block [overflow-wrap:anywhere]">
                    {why}
                  </span>
                ))}
              </li>
            ))}
          </ul>
        )}
        {looked.length > 0 && (
          <details>
            <summary className="w-fit cursor-pointer underline underline-offset-4">
              {looked.length === 1 ? "The page" : `The ${looked.length} pages`} that were looked at
            </summary>
            <ul className="mt-2 flex flex-col gap-1">
              {looked.map((p) => (
                <li key={p.path} className="[overflow-wrap:anywhere]">
                  {p.title}
                  {p.title !== p.path && <span className="text-fg-muted"> {p.path}</span>}
                  {p.msBefore > 0 && p.msAfter > 0 && (
                    <span className="text-fg-muted">
                      , {p.msBefore} ms before and {p.msAfter} ms after
                    </span>
                  )}
                </li>
              ))}
            </ul>
          </details>
        )}
        {children}
      </div>
    </Notice>
  );
}
