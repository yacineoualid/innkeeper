// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import {
  AgainService,
  DomainRenewal,
  HolderProof,
  MoveNeeds,
  type OwnDomain,
  OwnDomainService,
  OwnDomainState,
} from "@innkeeper/api";
import { Badge, type BadgeTone, Button, buttonClasses, Card, Notice } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatDate, sentence } from "../../lib/format.ts";
import { ManyOwn, those } from "./ManyOwn.tsx";
import { isMoving, targetText } from "./target.ts";

/** How often a list is read again while something is on its way. */
export const AGAIN = 5000;

/** The domains of a customer (ADR-0053, decision 20). */
export function OwnDomains({
  customerId,
  title,
  canManage,
}: {
  customerId: string;
  title: string;
  /** Whether they may order something. */
  canManage: boolean;
}) {
  const [many, setMany] = useState(false);
  const { data, error, isPending, refetch } = useQuery(
    OwnDomainService.method.listOwnDomains,
    { customerId },
    { refetchInterval: (q) => (q.state.data?.domains.some(isMoving) ? AGAIN : false) },
  );
  const several = those(data?.domains ?? []);
  const goods = useQuery(AgainService.method.listGoods, { customerId }, { enabled: canManage });
  return (
    <Card title={title}>
      <div className="flex flex-col gap-4">
        {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
        {isPending && <p className="text-fg-muted">Loading…</p>}
        {data && data.domains.length === 0 && (
          <p className="text-fg-muted">
            None yet. The DNS of domains that you have elsewhere is in your projects, under Domains.
          </p>
        )}
        {data && data.domains.length > 0 && (
          <ul aria-label={title} className="divide-y divide-line">
            {data.domains.map((d) => (
              <Item key={d.id} customerId={customerId} domain={d} />
            ))}
          </ul>
        )}
        {canManage && several.length > 1 && many && (
          <ManyOwn
            customerId={customerId}
            domains={several}
            onDone={refetch}
            onClose={() => setMany(false)}
          />
        )}
        {canManage && several.length > 1 && !many && (
          <div>
            <Button onClick={() => setMany(true)}>Change several at once…</Button>
          </div>
        )}
        {goods.data?.domains && (
          <p>
            <Link
              to="/panel/order"
              search={{ customer: customerId, what: "domain" }}
              className={buttonClasses({ variant: "secondary" })}
            >
              Order a domain, or move one here…
            </Link>
          </p>
        )}
      </div>
    </Card>
  );
}

/** What to do about a domain, or how it is, in one word or two. */
export function badgeOf(d: OwnDomain): { text: string; tone: BadgeTone } {
  switch (true) {
    case d.state === OwnDomainState.LEFT:
      return { text: "Moved away", tone: "neutral" };
    case d.state === OwnDomainState.GONE:
      return { text: "Gone", tone: "neutral" };
    case d.state === OwnDomainState.WENT_BACK:
      return { text: "Went back", tone: "neutral" };
    case !!d.goesBackAt:
      return { text: "Goes back", tone: "danger" };
    case d.comesBack:
      return { text: "Comes back", tone: "info" };
    case d.state === OwnDomainState.OUT:
      return { text: "Ran out", tone: "danger" };
    case !!d.move && d.move.needs !== MoveNeeds.UNSPECIFIED:
      return { text: "Needs you", tone: "lamp" };
    case d.move?.waitsForHolder:
      return { text: "Holder has to agree", tone: "warning" };
    case d.state === OwnDomainState.COMING:
      return { text: d.move ? "Moves here" : "On its way", tone: "info" };
    case d.proof === HolderProof.LATE:
      return { text: "Does not work", tone: "danger" };
    case d.proof === HolderProof.OPEN:
      return { text: "Confirm the address", tone: "lamp" };
    case d.nowhere:
      return { text: "Leads nowhere", tone: "warning" };
    case d.renewal === DomainRenewal.UNPAID:
      return { text: "Not paid", tone: "lamp" };
    case !!d.to:
      return { text: "Being changed", tone: "info" };
    case !!d.codeReadAt:
      return { text: "Can move away", tone: "info" };
    case d.renewal === DomainRenewal.ENDS:
      return { text: "Ends", tone: "neutral" };
  }
  return { text: "Registered", tone: "success" };
}

function Item({ customerId, domain: d }: { customerId: string; domain: OwnDomain }) {
  const badge = badgeOf(d);
  const over = [OwnDomainState.OUT, OwnDomainState.GONE].includes(d.state);
  const left = [OwnDomainState.LEFT, OwnDomainState.WENT_BACK].includes(d.state);
  const here = !over && !left;
  const facts = [
    left
      ? d.leftAt && `since ${formatDate(d.leftAt)}`
      : d.endsAt && `${over ? "on" : "until"} ${formatDate(d.endsAt)}`,
    here && !d.nowhere && d.leads && `leads to ${targetText(d.leads)}`,
  ].filter(Boolean);
  return (
    <li className="flex flex-col gap-1 py-3">
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
        <Link
          to="/panel/domains/$customerId/$domainId"
          params={{ customerId, domainId: d.id }}
          className="font-medium break-all underline underline-offset-4"
        >
          {d.name}
        </Link>
        <Badge tone={badge.tone}>{badge.text}</Badge>
      </div>
      {facts.length > 0 && (
        <p className="text-sm break-words text-fg-muted">{sentence(facts.join(", "))}</p>
      )}
    </li>
  );
}
