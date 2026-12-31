// SPDX-License-Identifier: AGPL-3.0-only

import type { AskSiteResponse, Domain, Site } from "@innkeeper/api";
import { lampButton, needButton, OnLamp } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { useState } from "react";
import { clockTime } from "../../../lib/glance.ts";
import { projectPath, sectionParams } from "../../../lib/projects.ts";

/** A line that somebody has to change at another provider, with a button for what goes in there. */
function Line({ type, name, value }: { type: string; name: string; value: string }) {
  const [copied, setCopied] = useState(false);
  return (
    <li className="flex flex-wrap items-center gap-x-6 gap-y-1.5 border-t border-on-lamp/30 py-2">
      <dl className="flex min-w-0 flex-1 flex-wrap gap-x-6 gap-y-1.5">
        <div className="w-14">
          <dt className="text-xs">Type</dt>
          <dd className="font-semibold">{type}</dd>
        </div>
        <div className="min-w-0 flex-[1_1_11rem]">
          <dt className="text-xs">Name</dt>
          <dd className="font-semibold [overflow-wrap:anywhere]">{name}</dd>
        </div>
        <div className="min-w-0 flex-[1_1_9rem]">
          <dt className="text-xs">Leads to</dt>
          <dd className="font-mono font-semibold [overflow-wrap:anywhere]">{value}</dd>
        </div>
      </dl>
      <button
        type="button"
        aria-label={`Copy ${value}, for ${name}`}
        className={lampButton}
        onClick={() => {
          void navigator.clipboard.writeText(value).then(() => setCopied(true));
        }}
      >
        {copied ? "Copied" : "Copy"}
      </button>
    </li>
  );
}

/**
 * What somebody has to change so that a site's domain leads here (ADR-0081). Its DNS is at another provider, or here
 * and nobody uses it yet, or here with a record of its own for the name.
 */
export function LeadHere({
  site,
  domain,
  asked,
  at,
  busy,
  onLook,
}: {
  site: Site;
  domain: Domain;
  asked?: AskSiteResponse;
  /** When it was looked at last. */
  at?: Date;
  busy: boolean;
  onLook: () => void;
}) {
  const { name, zone } = domain;
  const lines = zone ? [] : site.dnsRecords;
  const text = [
    `Please let ${name} lead to its new place. At the provider where its DNS is, change these lines, and take away others of the same name and type:`,
    "",
    ...lines.map((l) => `${l.type}  ${l.name}  ${l.value}`),
    "",
    "The mail of the domain is not touched by that.",
  ].join("\n");
  return (
    <OnLamp title={`Let ${name} lead here`}>
      <p className="-mt-3 text-sm">
        {!zone ? (
          <>
            Where you registered it, change {lines.length === 1 ? "this line" : "these lines"}, and
            take away others of the same name and type. Some providers write @ for the domain
            itself.
          </>
        ) : domain.zoneUsed ? (
          `The DNS of ${zone} is here, and has a record of its own that leads it elsewhere. Among its records, one click leads it here.`
        ) : (
          `The DNS of ${zone} is here, but nobody uses it yet: where you registered the domain, our name servers have to be entered.`
        )}{" "}
        We look every minute, and go on by ourselves.
      </p>
      {lines.length > 0 && (
        <ul aria-label={`Lines for ${name}`} className="border-b border-on-lamp/30 text-sm">
          {lines.map((l) => (
            <Line key={`${l.type} ${l.name}`} type={l.type} name={l.name} value={l.value} />
          ))}
        </ul>
      )}
      <div className="flex flex-wrap items-center gap-x-5 gap-y-2.5">
        {zone && (
          <Link
            to={projectPath}
            params={sectionParams(site.projectId, "domains")}
            state={{ asked: { open: "domain", which: zone } }}
            className={needButton}
          >
            {domain.zoneUsed ? "To its records" : "How that goes"}
          </Link>
        )}
        <button
          type="button"
          className={zone ? lampButton : needButton}
          disabled={busy}
          onClick={onLook}
        >
          Look now
        </button>
        {lines.length > 0 && (
          <a
            href={`mailto:?subject=${encodeURIComponent(`${name}: two lines to change`)}&body=${encodeURIComponent(text)}`}
            className="text-sm font-semibold underline underline-offset-4 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-on-lamp"
          >
            Send this to whoever looks after it
          </a>
        )}
        <p role="status" className="text-sm sm:ms-auto">
          {asked &&
            at &&
            (asked.addresses.length > 0
              ? `At ${clockTime(at)}, it still led to ${asked.addresses.slice(0, 2).join(" and ")}`
              : `At ${clockTime(at)}, it led nowhere`)}
        </p>
      </div>
    </OnLamp>
  );
}
