// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import {
  NumbersService,
  OrderService,
  type Product,
  ProductKind,
  ProductService,
  SellerService,
  Shelf,
} from "@innkeeper/api";
import {
  Badge,
  buttonClasses,
  EmptyState,
  Notice,
  PageHead,
  SegmentedControl,
  Thing,
  Things,
  textLink,
  thingLink,
} from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { Tag } from "lucide-react";
import { useState } from "react";
import { sums } from "../../lib/customers.ts";
import { errorMessage } from "../../lib/errors.ts";
import {
  bringsOf,
  isIn,
  type ProductGroup,
  pricesIn,
  productGroups,
  productsText,
  shelfTones,
  whatItIs,
} from "../../lib/products.ts";
import { shelfLabel } from "../../lib/sales.ts";
import { useWide } from "../../lib/wide.ts";

/** What is sold, with its prices, how many have it, and what it brings (ADR-0045, ADR-0084). */
export function ProductsPage({ canManage }: { canManage: boolean }) {
  const wide = useWide();
  const { data, error, isPending } = useQuery(ProductService.method.listProducts);
  const seller = useQuery(SellerService.method.readSeller).data?.seller;
  const numbers = useQuery(NumbersService.method.readNumbers, {}, { retry: false }).data;
  const shop = useQuery(OrderService.method.readShop, {}, { retry: false }).data;
  const [group, setGroup] = useState<ProductGroup>("all");
  // Endings of domains are products, too, and have a page of their own.
  const products = (data?.products ?? []).filter((p) => p.kind !== ProductKind.DOMAIN);
  const groups = productGroups.filter((g) => g.id === "all" || products.some((p) => isIn(p, g.id)));
  const now = groups.some((g) => g.id === group) ? group : "all";
  // What nobody sells any more comes last.
  const shown = products
    .filter((p) => isIn(p, now))
    .toSorted((a, b) => Number(a.shelf === Shelf.RETIRED) - Number(b.shelf === Shelf.RETIRED));
  const rows = shown.map((p) => ({
    product: p,
    costs: pricesIn(p, seller?.currency ?? ""),
    monthly: bringsOf(numbers, p.id).monthly,
  }));
  return (
    <div className="flex flex-col gap-5">
      <PageHead
        title="Products"
        actions={
          <>
            {shop?.settings?.open && shop.url && (
              <a
                href={shop.url}
                target="_blank"
                rel="noreferrer"
                className={buttonClasses({ variant: "secondary" })}
              >
                As people see it
              </a>
            )}
            {canManage && (
              <Link
                to="/console/sales/products/$productId"
                params={{ productId: "new" }}
                className={buttonClasses({ variant: "primary" })}
              >
                New product
              </Link>
            )}
          </>
        }
      >
        {data &&
          products.length > 0 &&
          productsText(products, numbers?.currencies.reduce((n, c) => n + c.customers, 0) ?? 0)}
      </PageHead>
      {canManage && seller && seller.id === "" && (
        <Notice tone="info">
          Nobody has looked through{" "}
          <Link
            to="/console/sales/{-$section}"
            params={{ section: "seller" }}
            className="font-medium underline"
          >
            who sells
          </Link>{" "}
          yet: what the setup asked is there. It will be on every invoice.
        </Notice>
      )}
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {isPending && <p className="text-fg-muted">Loading…</p>}
      {data && products.length === 0 && (
        <EmptyState icon={<Tag size={28} />} title="No products yet">
          A product is hosting with one of your plans, more of something for a project, or anything
          else that is on the bill.
        </EmptyState>
      )}
      {groups.length > 2 && (
        <div>
          <SegmentedControl
            legend="Which products"
            hideLegend
            name="which"
            value={now}
            onChange={setGroup}
            options={groups.map((g) => ({ value: g.id, label: g.label }))}
          />
        </div>
      )}
      {rows.length > 0 && (wide ? <Table rows={rows} /> : <List rows={rows} />)}
      {rows.length > 0 && (
        <p className="text-sm text-fg-muted">
          What a product brings is without tax, and a year counts as a twelfth, as in{" "}
          <Link
            to="/console/sales/{-$section}"
            params={{ section: "numbers" }}
            className={textLink}
          >
            the numbers
          </Link>
          .
        </p>
      )}
    </div>
  );
}

interface Row {
  product: Product;
  costs: ReturnType<typeof pricesIn>;
  monthly: ReturnType<typeof bringsOf>["monthly"];
}

const OnShelf = ({ product: p }: { product: Product }) => (
  <Badge tone={shelfTones[p.shelf]}>{shelfLabel(p.shelf)}</Badge>
);

function Table({ rows }: { rows: Row[] }) {
  return (
    <div className="overflow-x-auto rounded-xl border border-line bg-surface px-5 pt-1 pb-2 text-sm">
      <table className="w-full border-collapse">
        <caption className="sr-only">Products</caption>
        <thead>
          <tr className="text-fg-muted">
            {[
              "Product",
              "Each month",
              "Each year",
              "Have it",
              "Brings a month",
              "Who can get it",
            ].map((h, i) => (
              <th
                key={h}
                scope="col"
                className={`h-10 pe-5 font-medium whitespace-nowrap last:pe-0 ${i > 0 && i < 5 ? "text-end" : "text-start"}`}
              >
                {h}
              </th>
            ))}
          </tr>
        </thead>
        <tbody className="divide-y divide-line border-t border-line">
          {rows.map(({ product: p, costs, monthly }) => (
            <tr key={p.id}>
              <th scope="row" className="py-2 pe-5 text-start font-normal">
                <Link
                  to="/console/sales/products/$productId"
                  params={{ productId: p.id }}
                  className="font-semibold underline-offset-4 [overflow-wrap:anywhere] hover:underline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-focus"
                >
                  {p.name}
                </Link>
                <span className="block text-fg-muted [overflow-wrap:anywhere]">{whatItIs(p)}</span>
              </th>
              {costs.month || costs.year ? (
                <>
                  <td className="py-2 pe-5 text-end whitespace-nowrap tabular-nums">
                    {costs.month ?? "–"}
                  </td>
                  <td className="py-2 pe-5 text-end whitespace-nowrap tabular-nums">
                    {costs.year ?? "–"}
                    {costs.others.length > 0 && (
                      <span className="block text-fg-muted">and {costs.others.length} more</span>
                    )}
                  </td>
                </>
              ) : (
                <td colSpan={2} className="py-2 pe-5 text-end tabular-nums">
                  {costs.others.join(", ") || <span className="text-fg-muted">No price</span>}
                </td>
              )}
              <td className="py-2 pe-5 text-end tabular-nums">{p.subscriptions}</td>
              <td className="py-2 pe-5 text-end whitespace-nowrap tabular-nums">
                {monthly.length > 0 ? sums(monthly) : "–"}
              </td>
              <td className="py-2">
                <OnShelf product={p} />
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

function List({ rows }: { rows: Row[] }) {
  return (
    <Things label="Products">
      {rows.map(({ product: p, costs }) => (
        <Thing
          key={p.id}
          title={
            <Link
              to="/console/sales/products/$productId"
              params={{ productId: p.id }}
              className={thingLink}
            >
              {p.name}
            </Link>
          }
          status={<OnShelf product={p} />}
          opens
        >
          {[
            costs.month && `${costs.month} a month`,
            costs.year && `${costs.year} a year`,
            ...costs.others,
          ]
            .filter(Boolean)
            .join(", ") || "No price"}
          {p.subscriptions > 0 && ` · ${p.subscriptions} have it`}
        </Thing>
      ))}
    </Things>
  );
}
