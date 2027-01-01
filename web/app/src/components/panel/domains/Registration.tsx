// SPDX-License-Identifier: AGPL-3.0-only

import {
  DomainRenewal,
  type OwnDomain,
  OwnDomainState,
  type ReadOwnDomainResponse,
  type Subscription,
} from "@innkeeper/api";
import { Aside, Button, buttonClasses, Card, Facts } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { useState } from "react";
import { formatDate } from "../../../lib/format.ts";
import { Away, hasHolder, Leads, rights, Whose } from "../../domains/OwnDomainPage.tsx";
import { targetText } from "../../domains/target.ts";
import { eachTime } from "./DomainList.tsx";

type Open = "whose" | "leads" | "away";

const titles: Record<Open, string> = {
  whose: "Whose it is",
  leads: "Where it leads",
  away: "Moving it to another provider",
};

const plain = "underline underline-offset-4";

/** Until when a domain is somebody's, whose it is, and how it moves away: what is with the registry. */
export function Registration({
  customerId,
  data,
  domain: d,
  contract,
  canManage,
  onChange,
}: {
  customerId: string;
  data: ReadOwnDomainResponse;
  domain: OwnDomain;
  contract: Subscription | undefined;
  canManage: boolean;
  onChange: () => Promise<unknown>;
}) {
  const [open, setOpen] = useState<Open>();
  const part = { customerId, data, domain: d, canManage, onChange };
  const until = d.endsAt && formatDate(d.endsAt);
  const h = data.holder;
  const costs = eachTime(contract);
  const there = d.state === OwnDomainState.THERE;
  const facts: [string, string][] = [
    ...(d.renewal === DomainRenewal.RENEWS
      ? [["Renews by itself", costs || "Each year"] as [string, string]]
      : d.renewal === DomainRenewal.ENDS
        ? [["Renews by itself", "No"] as [string, string]]
        : []),
    ...(h && hasHolder(d)
      ? [["Whose it is", h.firm || `${h.firstName} ${h.lastName}`.trim()] as [string, string]]
      : []),
    ["Registered with", data.registrar],
    ...(there && d.leads && !d.leads.projectId
      ? [["Leads to", targetText(d.leads)] as [string, string]]
      : []),
    ...(there && d.lockable
      ? [["Moving away", d.locked ? "Locked" : "Not locked"] as [string, string]]
      : []),
  ];
  return (
    <Card
      title={
        d.state === OwnDomainState.OUT
          ? `It ran out${until ? ` on ${until}` : ""}`
          : there && until
            ? `Yours until ${until}`
            : "Its registration"
      }
    >
      <div className="flex flex-col gap-4 text-sm">
        <Facts facts={facts.filter(([, value]) => value)} />
        {(hasHolder(d) || there) && (
          <div className="flex flex-wrap gap-2">
            {hasHolder(d) && <Button onClick={() => setOpen("whose")}>Whose it is…</Button>}
            {there && <Button onClick={() => setOpen("leads")}>Where it leads…</Button>}
            {there && <Button onClick={() => setOpen("away")}>Move it away…</Button>}
          </div>
        )}
        {there && d.subscriptionId && d.renewal === DomainRenewal.RENEWS && (
          <p className="text-fg-muted">
            To end it, go to{" "}
            <Link to="/panel/products" className={plain}>
              What you have
            </Link>
            . It is yours until its last day.
          </p>
        )}
      </div>
      {open && (
        <Aside
          open
          title={titles[open]}
          description={open === "whose" ? rights : d.name}
          onClose={() => setOpen(undefined)}
        >
          {open === "whose" && <Whose {...part} />}
          {open === "leads" && <Leads {...part} />}
          {open === "away" && <Away {...part} />}
        </Aside>
      )}
    </Card>
  );
}

/** One that somebody has with another company: there it is renewed and paid, and from there it can move here. */
export function WithOthers({
  projectId,
  customerId,
  name,
  sold,
}: {
  projectId: string;
  customerId: string;
  name: string;
  /** Whether the host sells domains, so that this one could be here as well. */
  sold: boolean;
}) {
  return (
    <Card title="Registered with another company">
      <div className="flex flex-col items-start gap-3 text-sm">
        <p className="text-fg-muted">
          There you renew it, and pay for it. We do not know until when.
        </p>
        {sold && (
          <Link
            to="/panel/order"
            search={{ customer: customerId, what: "domain" }}
            state={{ asked: { open: "order", which: name, part: "move", projectId } }}
            className={buttonClasses({ variant: "secondary" })}
          >
            Move it here…
          </Link>
        )}
      </div>
    </Card>
  );
}
