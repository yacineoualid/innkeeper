// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { type Reseller, ResellerService, ResellerStopKind } from "@innkeeper/api";
import { Button, Notice, TextArea } from "@innkeeper/ui";
import { type FormEvent, useState } from "react";
import { formatTime } from "../../lib/format.ts";
import { howMany } from "../../lib/resellers.ts";
import { useAction } from "../domains/useAction.ts";

/** Why a reseller may change nothing for now, for them and for the staff. */
export function Stops({ reseller: r, staff }: { reseller: Reseller; staff: boolean }) {
  if (r.stops.length === 0) return null;
  return (
    <Notice
      tone="warning"
      title={
        staff
          ? "They change nothing as a reseller for now"
          : "Your host has stopped this for now: you can look at everything and answer tickets, and change nothing"
      }
    >
      <ul className="flex flex-col gap-2">
        {r.stops.map((s) => (
          <li key={s.kind}>
            <p className="break-words whitespace-pre-line">{s.reason}</p>
            <p className="mt-1 text-xs">
              Since {formatTime(s.at)}
              {s.by && `, by ${s.by}`}
            </p>
          </li>
        ))}
      </ul>
      {!staff && (
        <p className="mt-2">
          {r.suspended > 0
            ? `Your host has suspended ${howMany(r.suspended, "project", "projects")} of your customers because of that. Their people read why in the panel.`
            : "The sites of your customers are not touched by that."}
        </p>
      )}
    </Notice>
  );
}

/**
 * Stops a reseller, and lets them go on (ADR-0068, decision 14). What their customers have goes on
 * meanwhile, unless somebody suspends it here, for all at once.
 */
export function StopReseller({
  reseller: r,
  onChange,
}: {
  reseller: Reseller;
  onChange: () => Promise<unknown>;
}) {
  const client = createClient(ResellerService, useTransport());
  const { busy, error, run } = useAction(onChange);
  const [asks, setAsks] = useState<"stop" | "projects">();
  const [reason, setReason] = useState("");
  const ours = r.stops.some((s) => s.kind === ResellerStopKind.STAFF);
  const done = async () => {
    setAsks(undefined);
    setReason("");
    await onChange();
  };
  const ask = (what: "stop" | "projects") => () => {
    setReason("");
    setAsks(what);
  };
  return (
    <div className="flex flex-col gap-3">
      <Stops reseller={r} staff />
      {r.suspended > 0 && (
        <p className="text-sm">
          {howMany(r.suspended, "project", "projects")} of their customers{" "}
          {r.suspended === 1 ? "is" : "are"} suspended because of them.
        </p>
      )}
      {asks ? (
        <form
          aria-label={asks === "stop" ? `Stop ${r.name}` : `Suspend the projects below ${r.name}`}
          onSubmit={(e: FormEvent) => {
            e.preventDefault();
            void run(
              asks,
              () =>
                asks === "stop"
                  ? client.stopReseller({ id: r.id, reason })
                  : client.suspendTheirProjects({ id: r.id, reason }),
              done,
            );
          }}
          className="flex flex-col gap-3 rounded-md border border-line p-3"
        >
          <p className="text-sm">
            {asks === "stop"
              ? `${r.name} still sees everything, and answers tickets. They can add and change nothing any more. The projects of their customers go on.`
              : `This stops ${howMany(r.sites, "site", "sites")} of ${howMany(r.customers, "customer", "customers")} who have perhaps paid ${r.name}. Nothing is removed, and mail that comes in is kept.`}
          </p>
          <TextArea
            label="Why"
            hint={
              asks === "stop"
                ? "Their people read this."
                : "The people of these projects read this in the panel, and get no email. Say whom they can ask."
            }
            required
            rows={3}
            maxLength={1000}
            value={reason}
            onChange={(e) => setReason(e.target.value)}
          />
          {error && <Notice tone="danger">{error}</Notice>}
          <div className="flex flex-wrap gap-2">
            <Button
              type="submit"
              variant="danger"
              busy={busy !== ""}
              disabled={reason.trim() === ""}
            >
              {asks === "stop"
                ? `Stop ${r.name}`
                : `Suspend ${howMany(r.projects - r.suspended, "project", "projects")}`}
            </Button>
            <Button disabled={busy !== ""} onClick={() => setAsks(undefined)}>
              Cancel
            </Button>
          </div>
        </form>
      ) : (
        <>
          {error && <Notice tone="danger">{error}</Notice>}
          <div className="flex flex-wrap gap-2">
            {ours ? (
              <Button
                busy={busy === "on"}
                onClick={() => void run("on", () => client.letResellerGoOn({ id: r.id }))}
              >
                Let them go on
              </Button>
            ) : (
              <Button onClick={ask("stop")}>Stop them…</Button>
            )}
            {r.stops.length > 0 && r.projects > r.suspended && (
              <Button onClick={ask("projects")}>Suspend the projects of their customers…</Button>
            )}
            {r.suspended > 0 && (
              <Button
                busy={busy === "projects on"}
                onClick={() =>
                  void run("projects on", () => client.letTheirProjectsGoOn({ id: r.id }))
                }
              >
                Let these projects go on
              </Button>
            )}
          </div>
        </>
      )}
    </div>
  );
}
