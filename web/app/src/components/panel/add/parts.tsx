// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { HostingService, type LimitKind, PlanService } from "@innkeeper/api";
import { Button, buttonClasses, Notice } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { type ReactNode, useEffect, useId, useRef, useState } from "react";
import { fullOf, roomFor } from "../../../lib/windows.ts";
import { Follows, pays } from "../../sales/ChangeIt.tsx";
import { useNextPlan } from "./nextPlan.ts";

/** What the window has worked out, in a sentence, and behind "More" all of it to be changed. */
export function Worked({
  says,
  stuck = false,
  children,
}: {
  says: string;
  /** Something of it has to be put right first. */
  stuck?: boolean;
  children: ReactNode;
}) {
  const [opened, setOpen] = useState(false);
  const open = opened || stuck;
  const id = useId();
  return (
    <div className="border-y border-line py-1">
      <div className="flex items-center gap-3">
        <p className="min-w-0 flex-1 py-2 text-fg-muted">{says}</p>
        <Button
          variant="ghost"
          aria-expanded={open}
          aria-controls={id}
          className="-me-2 shrink-0 text-primary-fg"
          onClick={() => setOpen(!open)}
        >
          More
        </Button>
      </div>
      <div id={id} hidden={!open} className="pt-1 pb-4">
        <div className="flex flex-col gap-4">{children}</div>
      </div>
    </div>
  );
}

/** Names and what they are, one under the other, such as what a program asks for. */
export function Facts({ label, facts }: { label: string; facts: [name: string, value: string][] }) {
  return (
    <dl aria-label={label} className="divide-y divide-line border-y border-line">
      {facts.map(([name, value]) => (
        <div key={name} className="flex flex-wrap justify-between gap-x-4 gap-y-0.5 py-2">
          <dt className="text-fg-muted">{name}</dt>
          <dd className="font-mono select-all [overflow-wrap:anywhere]">{value}</dd>
        </div>
      ))}
    </dl>
  );
}

/** The two buttons at the end of a window. */
export function Ends({ children }: { children: ReactNode }) {
  return <div className="flex flex-wrap gap-2.5">{children}</div>;
}

/**
 * Whether the plan has room for another one. Once somebody could begin to type it stays so: what they have typed
 * does not go away.
 */
export function useRoom(projectId: string, kind: LimitKind, made: boolean) {
  const { data, isPending } = useQuery(PlanService.method.readProjectLimits, { projectId });
  const begun = useRef(false);
  const room = roomFor(data?.limits?.limits, kind);
  const full = !made && !begun.current && room?.full ? room : undefined;
  useEffect(() => {
    if (!isPending && !room?.full) begun.current = true;
  }, [isPending, room?.full]);
  return { full, isPending };
}

/** That a plan has no room for another one, and the next plan with its price, before anybody types anything. */
export function NoRoom({
  projectId,
  kind,
  room,
  onClose,
}: {
  projectId: string;
  kind: LimitKind;
  room: { most: number; used: number };
  onClose: () => void;
}) {
  const accounts = useQuery(HostingService.method.listAccounts, {});
  const project = accounts.data?.accounts.find((a) => a.id === projectId);
  const { staff, next, loading, hidden, change, busy, error } = useNextPlan(
    project,
    kind,
    room.used,
  );
  return (
    <div className="flex flex-col gap-4">
      <p role="status">{fullOf(kind, room, staff ? "The project's plan" : undefined)}</p>
      {next ? (
        <section
          aria-label="What comes next"
          className="flex flex-col gap-2 rounded-xl border border-line bg-canvas p-4"
        >
          <div className="flex flex-wrap items-baseline justify-between gap-x-3">
            <h3 className="text-base font-semibold">{next.productName}</h3>
            <span className="font-semibold">{pays(next)}</span>
          </div>
          <Follows choice={next} atOnce={false} staff={false} reseller={false} />
        </section>
      ) : (
        !loading &&
        accounts.data && (
          <p>
            {staff
              ? "Give the project another plan, or a limit of its own."
              : hidden
                ? "Whoever orders for you can take a bigger plan, under Products."
                : "There is no bigger plan to order here. Ask us, and we find a way."}
          </p>
        )
      )}
      {error && <Notice tone="danger">{error}</Notice>}
      <Ends>
        {next ? (
          <Button
            variant="primary"
            size="md"
            busy={busy}
            className="flex-1"
            onClick={() => void change()}
          >
            Change to {next.productName}
          </Button>
        ) : staff ? (
          <Link to="/console/accounts" onClick={onClose} className={buttonClasses()}>
            To its plan
          </Link>
        ) : (
          !loading &&
          !hidden && (
            <Link to="/panel/help" onClick={onClose} className={buttonClasses()}>
              Ask for help
            </Link>
          )
        )}
        <Button size={next ? "md" : undefined} onClick={onClose}>
          Not now
        </Button>
      </Ends>
    </div>
  );
}
