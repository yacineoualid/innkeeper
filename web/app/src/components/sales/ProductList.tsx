// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  Period,
  type Price,
  type Product,
  ProductKind,
  ProductService,
  SellerService,
  Shelf,
} from "@innkeeper/api";
import { Badge, Button, Card, EmptyState, Notice } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { Tag } from "lucide-react";
import { type FormEvent, useState } from "react";
import { languageName } from "../../lib/billing.ts";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";
import {
  extrasText,
  type PriceDraft,
  priceDrafts,
  pricesOf,
  priceText,
  shelfLabel,
} from "../../lib/sales.ts";
import { PriceChangeForm } from "./PriceChangeForm.tsx";
import { PriceFields } from "./PriceFields.tsx";
import { ProductForm } from "./ProductForm.tsx";

/** What is sold, and for managers forms to add and change it (ADR-0045). */
export function ProductList({ canManage }: { canManage: boolean }) {
  const { data, error, isPending, refetch } = useQuery(ProductService.method.listProducts);
  const seller = useQuery(SellerService.method.readSeller).data?.seller;
  const products = data?.products ?? [];
  // A new form after each product that was made.
  const [made, setMade] = useState(0);
  return (
    <>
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
      <Card title="Products">
        {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
        {isPending && <p className="text-fg-muted">Loading…</p>}
        {data &&
          (products.length === 0 ? (
            <EmptyState icon={<Tag size={28} />} title="No products yet">
              A product is hosting with one of your plans, more of something for a project, or
              anything else that is on the bill.
            </EmptyState>
          ) : (
            <ul aria-label="Products" className="divide-y divide-line">
              {products.map((p) => (
                <ProductItem key={p.id} product={p} canManage={canManage} onChange={refetch} />
              ))}
            </ul>
          ))}
      </Card>
      {canManage && data && (
        <Card title="New product">
          <ProductForm
            key={made}
            language={data.language || "en"}
            onDone={async () => {
              await refetch();
              setMade((n) => n + 1);
            }}
          />
        </Card>
      )}
    </>
  );
}

const tones = {
  [Shelf.UNSPECIFIED]: "neutral",
  [Shelf.PREPARING]: "info",
  [Shelf.ON_SALE]: "success",
  [Shelf.ON_REQUEST]: "neutral",
  [Shelf.RETIRED]: "neutral",
} as const;

/** How many have a product at a price. */
function Have({ count }: { count: number }) {
  if (count === 0) return null;
  return <span className="text-fg-muted"> · {count === 1 ? "1 has it" : `${count} have it`}</span>;
}

/** What a product does, in a line. */
function whatItIs(p: Product): string {
  if (p.kind === ProductKind.HOSTING) return `Hosting with the plan ${p.planName}`;
  if (p.kind === ProductKind.EXTRA) return `Extra: ${extrasText(p.extras)}`;
  return "Only on the bill";
}

function ProductItem({
  product,
  canManage,
  onChange,
}: {
  product: Product;
  canManage: boolean;
  onChange: () => Promise<unknown>;
}) {
  const [mode, setMode] = useState<"view" | "edit" | "prices" | "old" | "remove">("view");
  const view = () => setMode("view");
  async function done() {
    await onChange();
    view();
  }
  const { name } = product;
  return (
    <li className="flex flex-col gap-3 py-3">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="flex min-w-0 flex-col gap-1">
          <p className="flex flex-wrap items-center gap-2">
            <span className="font-medium break-words">{name}</span>
            <Badge tone={tones[product.shelf]}>{shelfLabel(product.shelf)}</Badge>
          </p>
          {product.words.map((w) => (
            <p key={w.language} className="text-sm break-words">
              In {languageName(w.language)}: <span lang={w.language}>{w.name}</span>
            </p>
          ))}
          <p className="text-sm">{whatItIs(product)}</p>
          {product.description && (
            <p className="text-sm break-words whitespace-pre-line text-fg-muted">
              {product.description}
            </p>
          )}
          {product.prices.length > 0 ? (
            <ul aria-label={`Prices of ${name}`} className="text-sm">
              {product.prices.map((p) => (
                <li key={p.id}>
                  {priceText(p)}
                  <Have count={p.subscriptions} />
                </li>
              ))}
            </ul>
          ) : (
            <p className="text-sm text-fg-muted">It has no price.</p>
          )}
        </div>
        {mode === "view" && (
          <div className="flex flex-wrap gap-2">
            {canManage && (
              <>
                <Button onClick={() => setMode("edit")} aria-label={`Change ${name}`}>
                  Change
                </Button>
                <Button onClick={() => setMode("prices")} aria-label={`Set the prices of ${name}`}>
                  Prices
                </Button>
              </>
            )}
            <Button onClick={() => setMode("old")} aria-label={`Earlier prices of ${name}`}>
              Earlier prices
            </Button>
            {canManage && (
              <Button onClick={() => setMode("remove")} aria-label={`Remove ${name}`}>
                Remove
              </Button>
            )}
          </div>
        )}
      </div>
      {mode === "edit" && (
        <div className="rounded-md border border-line p-3">
          <ProductForm
            product={product}
            language={product.language || "en"}
            onDone={done}
            onCancel={view}
          />
        </div>
      )}
      {mode === "prices" && <PriceForm product={product} onDone={done} onCancel={view} />}
      {mode === "old" && <EarlierPrices product={product} canManage={canManage} onClose={view} />}
      {mode === "remove" && <RemoveProduct product={product} onDone={onChange} onCancel={view} />}
    </li>
  );
}

function PriceForm({
  product,
  onDone,
  onCancel,
}: {
  product: Product;
  onDone: () => Promise<unknown>;
  onCancel: () => void;
}) {
  const client = createClient(ProductService, useTransport());
  const currencies = useQuery(SellerService.method.listCurrencies).data?.currencies ?? [];
  const usual = useQuery(SellerService.method.readSeller).data?.seller?.currency ?? "";
  const [drafts, setDrafts] = useState<PriceDraft[]>(() => priceDrafts(product.prices));
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  async function save(event: FormEvent) {
    event.preventDefault();
    const offered = pricesOf(drafts, currencies);
    if ("error" in offered) return setError(offered.error);
    setBusy(true);
    setError(undefined);
    try {
      await client.setPrices({ productId: product.id, prices: offered.prices });
      await onDone();
    } catch (e) {
      setError(errorMessage(e));
      setBusy(false);
    }
  }
  return (
    <form
      onSubmit={save}
      noValidate
      aria-label={`Prices of ${product.name}`}
      className="flex flex-col gap-4 rounded-md border border-line p-3"
    >
      <PriceFields currencies={currencies} usual={usual} drafts={drafts} onChange={setDrafts} />
      <Notice tone="info">
        A new price is for those who take the product from now on. Whoever has it keeps the price
        that they took it at. To change it for them, too, save it first, and then look at the
        earlier prices.
      </Notice>
      {error && <Notice tone="danger">{error}</Notice>}
      <div className="flex flex-wrap gap-2">
        <Button type="submit" variant="primary" busy={busy}>
          Save prices
        </Button>
        <Button onClick={onCancel} disabled={busy}>
          Cancel
        </Button>
      </div>
    </form>
  );
}

function EarlierPrices({
  product,
  canManage,
  onClose,
}: {
  product: Product;
  canManage: boolean;
  onClose: () => void;
}) {
  const [changes, setChanges] = useState("");
  const [started, setStarted] = useState(false);
  const { data, error, isPending } = useQuery(ProductService.method.listPrices, {
    productId: product.id,
  });
  const ended = (data?.prices ?? []).filter((p: Price) => p.endedAt);
  // What is offered now in its place.
  const now = (old: Price) =>
    product.prices.find(
      (p) => p.period === old.period && p.amount?.currency === old.amount?.currency,
    );
  return (
    <div className="flex flex-col gap-3 rounded-md border border-line p-3">
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {isPending && <p className="text-fg-muted">Loading…</p>}
      {data && ended.length === 0 && (
        <p className="text-sm">{product.name} has had no other prices.</p>
      )}
      {ended.length > 0 && (
        <ul aria-label={`Earlier prices of ${product.name}`} className="text-sm">
          {ended.map((p) => (
            <li key={p.id}>
              {priceText(p)}
              <span className="text-fg-muted">
                {" "}
                · from {formatTime(p.createdAt)} to {formatTime(p.endedAt)}
              </span>
              <Have count={p.subscriptions} />
              {canManage && p.subscriptions > 0 && p.period !== Period.ONCE && now(p) && (
                <div className="py-2">
                  {changes === p.id ? (
                    <PriceChangeForm
                      from={p}
                      to={now(p) as Price}
                      onDone={() => {
                        setChanges("");
                        setStarted(true);
                      }}
                      onCancel={() => setChanges("")}
                    />
                  ) : (
                    <Button
                      aria-label={`Change it for them… ${priceText(p)}`}
                      onClick={() => {
                        setChanges(p.id);
                        setStarted(false);
                      }}
                    >
                      Change it for them…
                    </Button>
                  )}
                </div>
              )}
            </li>
          ))}
        </ul>
      )}
      {started && (
        <Notice tone="success">
          They get an email. What becomes of it is under{" "}
          <Link
            to="/console/sales/{-$section}"
            params={{ section: "renewals" }}
            className="font-medium underline"
          >
            Renewals
          </Link>
          .
        </Notice>
      )}
      <div>
        <Button onClick={onClose}>Close</Button>
      </div>
    </div>
  );
}

function RemoveProduct({
  product,
  onDone,
  onCancel,
}: {
  product: Product;
  onDone: () => Promise<unknown>;
  onCancel: () => void;
}) {
  const client = createClient(ProductService, useTransport());
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  async function remove() {
    setBusy(true);
    setError(undefined);
    try {
      await client.removeProduct({ id: product.id });
      await onDone();
    } catch (e) {
      setError(errorMessage(e));
      setBusy(false);
    }
  }
  return (
    <div className="flex flex-col gap-3 rounded-md border border-line p-3">
      <p>
        Remove {product.name} with all its prices? If you only want to stop selling it, retire it.
      </p>
      {error && <Notice tone="danger">{error}</Notice>}
      <div className="flex flex-wrap gap-2">
        <Button variant="danger" busy={busy} onClick={() => void remove()}>
          Remove {product.name}
        </Button>
        <Button onClick={onCancel} disabled={busy}>
          Cancel
        </Button>
      </div>
    </div>
  );
}
