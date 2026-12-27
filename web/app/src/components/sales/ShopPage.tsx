// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  type Need,
  type Order,
  OrderService,
  OrderState,
  type ReadShopResponse,
} from "@innkeeper/api";
import { Badge, Button, Card, Notice, Switch, type Tone } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";
import { moneyText } from "../../lib/money.ts";
import { needAbout } from "../../lib/shop.ts";

/** What a shop needs before people can order for themselves (ADR-0051, decision 1). */
export function ShopPage({ canManage }: { canManage: boolean }) {
  const { data, error, isPending, refetch } = useQuery(OrderService.method.readShop);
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
          <OpenOrClosed shop={data} missing={missing} canManage={canManage} onChange={refetch} />
        )}
      </Card>
      <Orders />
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

/** Whether the shop is open, and what to do about it. */
function OpenOrClosed({
  shop,
  missing,
  canManage,
  onChange,
}: {
  shop: ReadShopResponse;
  /** How many things are that nobody can do without. */
  missing: number;
  canManage: boolean;
  onChange: () => Promise<unknown>;
}) {
  const transport = useTransport();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const open = shop.settings?.open ?? false;
  const wait = shop.settings?.waitForDebits ?? false;

  async function set(settings: { open: boolean; waitForDebits: boolean }) {
    setBusy(true);
    setError(undefined);
    try {
      await createClient(OrderService, transport).setShop({ settings });
      await onChange();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="flex flex-col gap-4">
      {open ? (
        <Notice tone={shop.ready ? "success" : "warning"}>
          {shop.ready
            ? "It is open: everybody can order."
            : "It is open, and something is missing by now. Look at the list below."}
        </Notice>
      ) : (
        <Notice tone="info">
          {shop.ready
            ? "It is closed. All is there that it needs."
            : `It is closed. ${missing === 1 ? "One thing is" : `${missing} things are`} missing before it can open.`}
        </Notice>
      )}
      <p className="text-sm">
        It is at{" "}
        <a href={shop.url} target="_blank" rel="noreferrer" className={linkClasses}>
          {shop.url}
        </a>
        .{" "}
        {!open &&
          canManage &&
          "As long as it is closed, you can try it out there, and others cannot. The customer and the bill of such an order are real."}
      </p>
      {canManage && (
        <>
          <Switch
            label="Wait for the money of direct debits"
            hint="That takes about a week. Without it, an order is accepted as soon as the debit is on its way."
            checked={wait}
            disabled={busy}
            onChange={(on) => void set({ open, waitForDebits: on })}
          />
          <div className="flex flex-col items-start gap-2">
            {!open && (
              <p className="text-sm text-fg-muted">
                Innkeeper does not look yet at who orders. Before that comes, open it only to people
                whom you know.
              </p>
            )}
            <Button
              variant={open ? "secondary" : "primary"}
              busy={busy}
              disabled={!open && !shop.ready}
              onClick={() => void set({ open: !open, waitForDebits: wait })}
            >
              {open ? "Close the shop" : "Open the shop"}
            </Button>
          </div>
        </>
      )}
      {error && <Notice tone="danger">{error}</Notice>}
    </div>
  );
}

const states: Record<OrderState, { label: string; tone: Tone }> = {
  [OrderState.UNSPECIFIED]: { label: "", tone: "neutral" },
  [OrderState.OPEN]: { label: "Not paid", tone: "neutral" },
  [OrderState.MOVING]: { label: "Debit on its way", tone: "info" },
  [OrderState.WAITING]: { label: "Waits for a transfer", tone: "info" },
  [OrderState.ACCEPTED]: { label: "Accepted", tone: "success" },
  [OrderState.LAPSED]: { label: "Lapsed", tone: "neutral" },
  [OrderState.DROPPED]: { label: "Nobody paid", tone: "neutral" },
  [OrderState.ODD]: { label: "Look at it", tone: "danger" },
};

/** What people ordered. Without any orders, there is nothing to say about them. */
function Orders() {
  const { data, error } = useQuery(OrderService.method.listOrders);
  if (error) return <Notice tone="danger">{errorMessage(error)}</Notice>;
  if (!data || data.orders.length === 0) return null;
  return (
    <Card title="Orders" description="Those that nobody paid are gone after a week.">
      <ul aria-label="Orders" className="divide-y divide-line">
        {data.orders.map((o) => (
          <OrderItem key={o.id} order={o} />
        ))}
      </ul>
    </Card>
  );
}

function OrderItem({ order: o }: { order: Order }) {
  const state = states[o.state];
  const more = [
    o.gross && moneyText(o.gross),
    o.voucher && `with ${o.voucher}`,
    o.transfer && "by transfer",
    o.again && "in the panel, by a customer",
    o.trial && "without real money",
  ].filter(Boolean);
  return (
    <li className="flex items-start justify-between gap-3 py-3">
      <div className="flex min-w-0 flex-col gap-1 text-sm">
        <p className="text-base font-medium break-words">
          {o.productName}
          {o.name && (
            <>
              {" · "}
              {o.customerId ? (
                <Link
                  to="/console/customers/$customerId"
                  params={{ customerId: o.customerId }}
                  className={linkClasses}
                >
                  {o.name}
                </Link>
              ) : (
                o.name
              )}
            </>
          )}
        </p>
        <p className="text-fg-muted">
          {o.number}
          {o.createdAt && `, ${formatTime(o.createdAt)}`} · {more.join(", ")}
          {o.invoiceId && o.customerId && (
            <>
              {" · "}
              <Link
                to="/console/bills/$customerId/$invoiceId"
                params={{ customerId: o.customerId, invoiceId: o.invoiceId }}
                className={linkClasses}
              >
                {o.invoiceNumber}
              </Link>
            </>
          )}
        </p>
        {(o.problem || o.refusal) && <p className="break-words">{o.problem || o.refusal}</p>}
        {o.siteWaits && (
          <p className="break-words">
            {o.siteProblem
              ? `Its site is not there yet: ${o.siteProblem}`
              : "Its site is being made."}
          </p>
        )}
      </div>
      <span className="shrink-0">
        <Badge tone={state.tone}>{state.label}</Badge>
      </span>
    </li>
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
