// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { type Need, OrderService } from "@innkeeper/api";
import { Badge, Card, Notice } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { errorMessage } from "../../lib/errors.ts";
import { needAbout } from "../../lib/shop.ts";

/** What a shop needs before people can order for themselves (ADR-0051, decision 1). */
export function ShopPage() {
  const { data, error, isPending } = useQuery(OrderService.method.readShop);
  const must = data?.needs.filter((n) => !n.advice) ?? [];
  const advice = data?.needs.filter((n) => n.advice) ?? [];
  const missing = must.filter((n) => !n.met).length;
  return (
    <>
      <Card
        title="Shop"
        description="Where people order for themselves, pay, and have their site a minute later."
      >
        {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
        {isPending && <p className="text-fg-muted">Loading…</p>}
        {data && (
          <Notice tone="info">
            {data.ready
              ? "All is there that a shop needs. It cannot be opened yet: that comes with one of the next versions."
              : `${missing === 1 ? "One thing is" : `${missing} things are`} missing before a shop can open. Opening it comes with one of the next versions.`}
          </Notice>
        )}
      </Card>
      {must.length > 0 && (
        <Card title="What a shop needs">
          <Needs label="What a shop needs" needs={must} />
        </Card>
      )}
      {advice.length > 0 && (
        <Card title="Better with it" description="A shop can open without these.">
          <Needs label="Better with it" needs={advice} />
        </Card>
      )}
    </>
  );
}

function Needs({ label, needs }: { label: string; needs: Need[] }) {
  return (
    <ul aria-label={label} className="divide-y divide-line">
      {needs.map((n) => (
        <Item key={n.kind} need={n} />
      ))}
    </ul>
  );
}

const linkClasses =
  "font-medium underline underline-offset-4 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-focus";

function Item({ need }: { need: Need }) {
  const about = needAbout(need);
  // One that this page does not know, and that is there, says nothing to anybody.
  if (!about && need.met) return null;
  return (
    <li className="flex items-start justify-between gap-3 py-3">
      <div className="flex min-w-0 flex-col gap-1">
        <p className="font-medium">{about?.label ?? need.missing}</p>
        {about && <p className="text-sm text-fg-muted">{about.why}</p>}
        {about && !need.met && (
          <p className="text-sm break-words">
            {need.missing}{" "}
            {"section" in about.to ? (
              <Link
                to="/console/sales/{-$section}"
                params={{ section: about.to.section === "products" ? undefined : about.to.section }}
                className={linkClasses}
              >
                {about.fix}
              </Link>
            ) : (
              <Link to={about.to.page} className={linkClasses}>
                {about.fix}
              </Link>
            )}
          </p>
        )}
      </div>
      <span className="shrink-0">
        {need.met ? (
          <Badge tone="success">Done</Badge>
        ) : (
          <Badge tone={need.advice ? "neutral" : "warning"}>
            {need.advice ? "Not yet" : "Missing"}
          </Badge>
        )}
      </span>
    </li>
  );
}
