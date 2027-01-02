// SPDX-License-Identifier: AGPL-3.0-only

import { NeedUrgency, type OpenNeed } from "@innkeeper/api";
import { Button, NothingNeeded, Notice, PageHead, SegmentedControl } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { type ReactNode, useId, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import type { NavGroup } from "../../lib/nav.ts";
import { backWhen, groupOf, summary, urgent, useNeeds, waiting } from "../../lib/needs.ts";
import { usePutAway } from "./Later.tsx";
import { LitNeeds, QuietNeeds } from "./Needs.tsx";

function Part({ title, note, children }: { title: string; note?: string; children: ReactNode }) {
  const id = useId();
  return (
    <section aria-labelledby={id} className="flex flex-col gap-2.5">
      <h2 id={id} className="text-lg font-semibold">
        {title}
        {note && " "}
        {note && <span className="ms-1 text-sm font-normal text-fg-muted">{note}</span>}
      </h2>
      {children}
    </section>
  );
}

/** All that waits for somebody: what is urgent, the rest of the day, and what is to come (ADR-0076). */
export function NeedsPage({
  groups,
  home,
  below,
}: {
  groups: NavGroup[];
  home: "/console" | "/panel";
  /** What is good to know besides, and waits for nobody. */
  below?: ReactNode;
}) {
  const { data, error, isPending } = useNeeds();
  const [kind, setKind] = useState("");
  if (error) return <Notice tone="danger">{errorMessage(error)}</Notice>;
  if (isPending) return <p className="text-fg-muted">Loading…</p>;
  const all = waiting(data.needs);
  const away = data.needs.filter((n) => n.awayUntil);
  const kinds = groups
    .flatMap((g) => (g.label ? [g.label] : []))
    .map((name) => ({ name, n: all.filter((x) => groupOf(groups, x) === name).length }))
    .filter((k) => k.n > 0);
  // The last of a kind may have been settled just now.
  const chosen = kinds.some((k) => k.name === kind) ? kind : "";
  const here = all.filter((n) => !chosen || groupOf(groups, n) === chosen);
  const of = (urgency: NeedUrgency) => here.filter((n) => n.urgency === urgency);
  const now = here.filter(urgent);
  const today = of(NeedUrgency.TODAY);
  const soon = of(NeedUrgency.SOON);
  return (
    <div className="flex flex-col gap-7">
      <PageHead
        title="What needs you"
        back={<Link to={home}>{home === "/console" ? "Overview" : "Home"}</Link>}
        actions={
          kinds.length > 1 && (
            <SegmentedControl
              legend="Of which kind"
              hideLegend
              name="kind"
              value={chosen}
              onChange={setKind}
              options={[
                { value: "", label: "All", aside: <Count n={all.length} /> },
                ...kinds.map((k) => ({
                  value: k.name,
                  label: k.name,
                  aside: <Count n={k.n} />,
                })),
              ]}
            />
          )
        }
      >
        {summary(all)}
      </PageHead>
      {all.length === 0 && <NothingNeeded />}
      {now.length > 0 && (
        <Part title="Now">
          <LitNeeds needs={now} label="What is urgent" />
        </Part>
      )}
      {today.length > 0 && (
        <Part title="Today">
          <QuietNeeds needs={today} label="What waits today" />
        </Part>
      )}
      {soon.length > 0 && (
        <Part title="Before it happens" note="Nothing is wrong yet.">
          <QuietNeeds needs={soon} label="What is to come" />
        </Part>
      )}
      {away.length > 0 && <Away needs={away} />}
      {below}
    </div>
  );
}

const Count = ({ n }: { n: number }) => (
  <span className="font-normal text-fg-muted tabular-nums">{n}</span>
);

/** What somebody has put away, and when it is back. */
function Away({ needs }: { needs: OpenNeed[] }) {
  const { back, error } = usePutAway();
  return (
    <section aria-label="You have put away" className="flex flex-col gap-1 text-sm">
      <h2 className="font-medium text-fg-muted">You have put away</h2>
      {error && <Notice tone="danger">{error}</Notice>}
      <ul>
        {needs.map((n) => (
          <li key={n.id} className="flex flex-wrap items-center gap-x-3.5 gap-y-1 py-1">
            <span className="font-medium">{n.title}</span>
            <span className="text-fg-muted">{backWhen(n.awayUntil)}</span>
            <Button
              variant="ghost"
              aria-label={`Bring it back: ${n.title}`}
              onClick={() => void back(n)}
            >
              Bring it back
            </Button>
          </li>
        ))}
      </ul>
    </section>
  );
}
