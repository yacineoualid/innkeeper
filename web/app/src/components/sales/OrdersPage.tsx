// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { type Order, OrderService, OrderState, ShopLooks } from "@innkeeper/api";
import {
  Badge,
  buttonClasses,
  Card,
  Columns,
  EmptyState,
  Facts,
  Notice,
  PageHead,
  Thing,
  Things,
  textLink,
} from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { ShoppingCart } from "lucide-react";
import { type ReactNode, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { calendarDay, formatTime, inWords } from "../../lib/format.ts";
import { moneyText } from "../../lib/money.ts";
import { howOrdered, newsOf, orderStates, ordersText } from "../../lib/orders.ts";
import { useWide } from "../../lib/wide.ts";
import { WaitingOrder } from "./WaitingOrder.tsx";

/** What people ordered: first those that wait for somebody, with why, then all others (ADR-0084). */
export function OrdersPage({ canManage }: { canManage: boolean }) {
  const wide = useWide();
  const orders = useQuery(OrderService.method.listOrders);
  const shop = useQuery(OrderService.method.readShop);
  const [done, setDone] = useState("");
  const all = orders.data?.orders ?? [];
  const waiting = all.filter((o) => o.state === OrderState.REVIEW);
  const others = all.filter((o) => o.state !== OrderState.REVIEW);
  const changed = () => Promise.all([orders.refetch(), shop.refetch()]);
  const open = shop.data?.settings?.open ?? false;
  return (
    <div className="flex flex-col gap-5">
      <PageHead
        title="Orders"
        actions={
          shop.data?.url && (
            <a
              href={shop.data.url}
              target="_blank"
              rel="noreferrer"
              className={buttonClasses({ variant: "secondary" })}
            >
              Look at the shop
            </a>
          )
        }
      >
        {orders.data && all.length > 0 && ordersText(all)}
      </PageHead>
      {orders.error && <Notice tone="danger">{errorMessage(orders.error)}</Notice>}
      {orders.isPending && <p className="text-fg-muted">Loading…</p>}
      {done && <Notice tone="success">{done}</Notice>}
      {waiting.map((o) => (
        <WaitingOrder
          key={o.id}
          order={o}
          canManage={canManage}
          onDone={async (text) => {
            setDone(text);
            await changed();
          }}
        />
      ))}
      <Columns
        beside={
          shop.data && (
            <>
              <YourShop open={open} shop={shop.data} />
              <ShopNeeds needs={shop.data.needs} />
            </>
          )
        }
      >
        {orders.data && all.length === 0 && (
          <EmptyState icon={<ShoppingCart size={28} />} title="No orders yet">
            {open
              ? "Once somebody orders in your shop, it stands here."
              : "People can order for themselves once your shop is open."}
          </EmptyState>
        )}
        {others.length > 0 && (wide ? <Table all={others} /> : <List all={others} />)}
        {others.length > 0 && (
          <p className="text-sm text-fg-muted">Those that nobody paid are gone after a week.</p>
        )}
      </Columns>
    </div>
  );
}

const looks: Record<ShopLooks, string> = {
  [ShopLooks.UNSPECIFIED]: "With something strange",
  [ShopLooks.SIGNS]: "With something strange",
  [ShopLooks.ALL]: "All of them",
  [ShopLooks.NONE]: "None",
};

const toShop = (children: ReactNode) => (
  <Link to="/console/sales/{-$section}" params={{ section: "shop" }} className={textLink}>
    {children}
  </Link>
);

function YourShop({
  open,
  shop,
}: {
  open: boolean;
  shop: { url: string; settings?: { waitForDebits: boolean; looks: ShopLooks } } & {
    lookedAt: number;
    lookedAtAccepted: number;
  };
}) {
  return (
    <Card
      title="Your shop"
      actions={<Badge tone={open ? "success" : "neutral"}>{open ? "Open" : "Closed"}</Badge>}
    >
      <div className="flex flex-col gap-4">
        {shop.url && (
          <p className="[overflow-wrap:anywhere]">
            {open ? "Everybody can order at " : "You can try it out at "}
            <a href={shop.url} target="_blank" rel="noreferrer" className={textLink}>
              {shop.url}
            </a>
            .
          </p>
        )}
        <Facts
          facts={[
            ["First orders that wait for you", looks[shop.settings?.looks ?? 0]],
            [
              "Direct debits",
              shop.settings?.waitForDebits ? "Wait for the money" : "Count at once",
            ],
            ...(shop.lookedAt > 0
              ? [
                  [
                    "In the last 90 days",
                    `${shop.lookedAt} waited, ${shop.lookedAtAccepted} accepted`,
                  ] as const,
                ]
              : []),
          ]}
        />
        <p>{toShop("How your shop works")}</p>
      </div>
    </Card>
  );
}

function ShopNeeds({ needs }: { needs: { met: boolean; advice: boolean }[] }) {
  const missing = needs.filter((n) => !n.advice && !n.met).length;
  const better = needs.filter((n) => n.advice && !n.met).length;
  if (needs.length === 0 || missing + better === 0) return null;
  const things = (n: number) => `${inWords(n)} thing${n === 1 ? " is" : "s are"}`;
  return (
    <Card title="What a shop needs">
      <div className="flex flex-col gap-3">
        <p>
          {missing > 0
            ? `${things(missing)} missing before it can open.`
            : `All is there that it needs. ${inWords(better)} more would make it better.`}
        </p>
        <p>{toShop("Show what it needs")}</p>
      </div>
    </Card>
  );
}

function Who({ order: o }: { order: Order }) {
  if (!o.customerId) return <>{o.name || "Somebody who left"}</>;
  return (
    <Link
      to="/console/customers/$customerId"
      params={{ customerId: o.customerId }}
      className={textLink}
    >
      {o.name}
    </Link>
  );
}

/** Its number, how it was ordered, and the bill that came of it. */
function More({ order: o }: { order: Order }) {
  return (
    <>
      {[o.number, ...howOrdered(o)].join(", ")}
      {o.invoiceId && o.customerId && (
        <>
          {" · "}
          <Link
            to="/console/bills/$customerId/$invoiceId"
            params={{ customerId: o.customerId, invoiceId: o.invoiceId }}
            className={textLink}
          >
            {o.invoiceNumber}
          </Link>
        </>
      )}
    </>
  );
}

const State = ({ order: o }: { order: Order }) => (
  <Badge tone={orderStates[o.state].tone}>{orderStates[o.state].label}</Badge>
);

const News = ({ order: o }: { order: Order }) =>
  newsOf(o).map((n) => (
    <span key={n} className="block [overflow-wrap:anywhere]">
      {n}
    </span>
  ));

function Table({ all }: { all: Order[] }) {
  return (
    <div className="overflow-x-auto rounded-xl border border-line bg-surface px-5 pt-1 pb-2 text-sm">
      <table className="w-full border-collapse">
        <caption className="sr-only">Orders</caption>
        <thead>
          <tr className="text-fg-muted">
            {["What", "Who", "When", "How it stands", "Sum"].map((h) => (
              <th
                key={h}
                scope="col"
                className={`h-10 pe-4 font-medium whitespace-nowrap last:pe-0 ${h === "Sum" ? "text-end" : "text-start"}`}
              >
                {h}
              </th>
            ))}
          </tr>
        </thead>
        <tbody className="divide-y divide-line border-t border-line">
          {all.map((o) => (
            <tr key={o.id}>
              <th scope="row" className="py-2.5 pe-4 text-start font-normal">
                <span className="block font-semibold [overflow-wrap:anywhere]">
                  {o.productName}
                </span>{" "}
                <span className="text-fg-muted">
                  <More order={o} />
                </span>{" "}
                <News order={o} />
              </th>
              <td className="py-2.5 pe-4 [overflow-wrap:anywhere]">
                <Who order={o} />
              </td>
              <td
                className="py-2.5 pe-4 whitespace-nowrap text-fg-muted"
                title={formatTime(o.createdAt)}
              >
                {o.createdAt && calendarDay(o.createdAt)}
              </td>
              <td className="py-2.5 pe-4">
                <State order={o} />
              </td>
              <td className="py-2.5 text-end whitespace-nowrap tabular-nums">
                {o.gross && moneyText(o.gross)}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

function List({ all }: { all: Order[] }) {
  return (
    <Things label="Orders">
      {all.map((o) => (
        <Thing
          key={o.id}
          title={<span className="font-semibold">{o.productName}</span>}
          status={<State order={o} />}
          actions={
            <span className="font-semibold tabular-nums">{o.gross && moneyText(o.gross)}</span>
          }
        >
          <Who order={o} />
          {o.createdAt && ` · ${calendarDay(o.createdAt)}`}
          <span className="block">
            <More order={o} />
          </span>
          <News order={o} />
        </Thing>
      ))}
    </Things>
  );
}
