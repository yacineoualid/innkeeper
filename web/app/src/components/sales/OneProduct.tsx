// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  LimitKind,
  NumbersService,
  PlanService,
  type Product,
  ProductKind,
  ProductService,
  ResellerService,
  Shelf,
} from "@innkeeper/api";
import {
  Badge,
  BigNumber,
  Button,
  Card,
  ChoiceGroup,
  Columns,
  Dialog,
  Notice,
  PageHead,
  textLink,
} from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate } from "@tanstack/react-router";
import { type ReactNode, useState } from "react";
import { languageName } from "../../lib/billing.ts";
import { sums } from "../../lib/customers.ts";
import { errorMessage } from "../../lib/errors.ts";
import { describeLimit, limitInfo, limitName } from "../../lib/plans.ts";
import { bringsOf, detailsOf, shelfTones, whatItIs } from "../../lib/products.ts";
import { describeResellerPlan } from "../../lib/resellers.ts";
import { extrasText, priceText, shelfLabel, shelves } from "../../lib/sales.ts";
import { PickCustomer } from "../customers/PickCustomer.tsx";
import { EarlierPrices } from "./EarlierPrices.tsx";
import { PriceForm } from "./PriceForm.tsx";
import { ProductForm } from "./ProductForm.tsx";

const back = <Link to="/console/sales/{-$section}">Products</Link>;

/** A new product, on a page of its own: it asks for more than fits a window. */
export function NewProduct() {
  const queries = useQueryClient();
  const navigate = useNavigate();
  const { data } = useQuery(ProductService.method.listProducts);
  return (
    <div className="flex flex-col gap-6">
      <PageHead title="New product" back={back}>
        Hosting with one of your plans, more of something for a project, or anything else that is on
        the bill.
      </PageHead>
      {data && (
        <div className="rounded-xl border border-line bg-surface p-5 sm:p-6">
          <ProductForm
            language={data.language || "en"}
            onDone={async (id) => {
              await queries.invalidateQueries();
              await navigate({
                to: "/console/sales/products/$productId",
                params: { productId: id },
              });
            }}
          />
        </div>
      )}
    </div>
  );
}

type Window = "prices" | "old" | "words" | "inside" | "give" | "remove";

/** All that one product is: what it costs, what is in it, what people read, and who can get it (ADR-0084). */
export function OneProduct({ id, canManage }: { id: string; canManage: boolean }) {
  const queries = useQueryClient();
  const navigate = useNavigate();
  const { data, error, isPending } = useQuery(ProductService.method.listProducts);
  const numbers = useQuery(NumbersService.method.readNumbers, {}, { retry: false }).data;
  const [window, setWindow] = useState<Window>();
  const p = data?.products.find((x) => x.id === id);
  const close = () => setWindow(undefined);
  const changed = async () => {
    await queries.invalidateQueries();
    close();
  };
  if (error) return <Notice tone="danger">{errorMessage(error)}</Notice>;
  if (isPending) return <p className="text-fg-muted">Loading…</p>;
  if (!p)
    return (
      <PageHead title="No such product" back={back}>
        It may have been removed.
      </PageHead>
    );
  const { monthly, ending } = bringsOf(numbers, p.id);
  const button = (what: Window, label: string) =>
    canManage && <Button onClick={() => setWindow(what)}>{label}</Button>;
  const canGive = canManage && p.shelf !== Shelf.RETIRED && p.shelf !== Shelf.PREPARING;
  return (
    <div className="flex flex-col gap-6">
      <PageHead
        title={p.name}
        back={back}
        status={<Badge tone={shelfTones[p.shelf]}>{shelfLabel(p.shelf)}</Badge>}
        actions={canGive && p.prices.length > 0 && button("give", "Give it to somebody…")}
      >
        {whatItIs(p)}.
      </PageHead>
      <div className="grid gap-3.5 sm:grid-cols-3">
        <BigNumber label="Have it" value={p.subscriptions.toLocaleString("en")} />
        <BigNumber label="Brings each month" value={monthly.length > 0 ? sums(monthly) : "–"}>
          Without tax
        </BigNumber>
        <BigNumber label="End soon" value={ending.toLocaleString("en")}>
          On a day that is known
        </BigNumber>
      </div>
      <Columns
        beside={
          <>
            <AsPeopleSeeIt product={p} />
            <WhoCanGetIt product={p} canManage={canManage} />
          </>
        }
      >
        <Card title="What it costs">
          <div className="flex flex-col gap-4">
            {p.prices.length === 0 ? (
              <p className="text-fg-muted">It has no price yet, so nobody can get it.</p>
            ) : (
              <ul aria-label={`Prices of ${p.name}`} className="divide-y divide-line">
                {p.prices.map((x) => (
                  <li
                    key={x.id}
                    className="flex flex-wrap items-baseline justify-between gap-x-5 py-2.5 first:pt-0"
                  >
                    <span className="text-base font-semibold">{priceText(x)}</span>{" "}
                    <span className="text-fg-muted">
                      {x.subscriptions === 1 ? "1 has it" : `${x.subscriptions} have it`}
                    </span>
                  </li>
                ))}
              </ul>
            )}
            <p className="text-fg-muted">
              A new price is for whoever takes it from then on. Who has it keeps theirs, until you
              change it for them: that is with the earlier prices.
            </p>
            <div className="flex flex-wrap gap-2">
              {button("prices", "Change the prices")}
              <Button onClick={() => setWindow("old")}>Earlier prices</Button>
            </div>
          </div>
        </Card>
        <Inside product={p} change={button("inside", "Change what is in it")} />
        <Card title="What people read">
          <div className="flex flex-col gap-4">
            <dl className="divide-y divide-line">
              {[p, ...p.words].map((w, n) => (
                <div key={w.language || n} className="py-2.5 first:pt-0">
                  <dt className="text-fg-muted">
                    In {languageName(n === 0 ? p.language || "en" : w.language)}
                  </dt>
                  <dd lang={n === 0 ? p.language || undefined : w.language}>
                    <span className="block font-semibold [overflow-wrap:anywhere]">{w.name}</span>{" "}
                    <span className="whitespace-pre-line [overflow-wrap:anywhere]">
                      {w.description || (
                        <span className="text-fg-muted">Nothing more is said of it.</span>
                      )}
                    </span>
                  </dd>
                </div>
              ))}
            </dl>
            <div>{button("words", "Change the words")}</div>
          </div>
        </Card>
        {canManage && (
          <div>
            <Button onClick={() => setWindow("remove")}>Remove it…</Button>
          </div>
        )}
      </Columns>
      {window === "prices" && <PriceForm product={p} onDone={changed} onClose={close} />}
      {window === "old" && (
        <Dialog
          open
          onOpenChange={(to) => !to && close()}
          title={`Earlier prices of ${p.name}`}
          footer={<Button onClick={close}>Close</Button>}
        >
          <EarlierPrices product={p} canManage={canManage} />
        </Dialog>
      )}
      {(window === "words" || window === "inside") && (
        <Dialog
          open
          onOpenChange={(to) => !to && close()}
          title={window === "words" ? "What people read" : "What is in it"}
          description={
            window === "inside" && p.subscriptions > 0
              ? "A change holds at once for all who have it."
              : undefined
          }
        >
          <ProductForm
            product={p}
            part={window}
            language={p.language || "en"}
            onDone={changed}
            onCancel={close}
          />
        </Dialog>
      )}
      {window === "give" && (
        <PickCustomer
          title={`Who gets ${p.name}?`}
          part="products"
          asked={{ show: "Give them a product" }}
          onClose={close}
        />
      )}
      {window === "remove" && (
        <Remove
          product={p}
          onClose={close}
          onDone={async () => {
            await navigate({ to: "/console/sales/{-$section}" });
            await queries.invalidateQueries();
          }}
        />
      )}
    </div>
  );
}

/** What of a plan people ask for first. */
const first = [
  LimitKind.DISK_SPACE,
  LimitKind.SITES,
  LimitKind.MAILBOXES,
  LimitKind.DATABASES,
  LimitKind.CPU,
  LimitKind.MEMORY,
];

function Inside({ product: p, change }: { product: Product; change: ReactNode }) {
  const hosting = p.kind === ProductKind.HOSTING;
  const plan = useQuery(PlanService.method.listPlans, {}, { enabled: hosting }).data?.plans.find(
    (x) => x.id === p.planId,
  );
  const reselling = p.kind === ProductKind.RESELLING;
  const resellerPlan = useQuery(
    ResellerService.method.listResellerPlans,
    {},
    { enabled: reselling },
  ).data?.plans.find((x) => x.id === p.resellerPlanId);
  const tiles = first.map((kind) => {
    const info = limitInfo(kind);
    const limit = plan?.limits.find((l) => l.kind === kind);
    return {
      kind,
      name: info ? limitName(info) : "",
      has: limit ? describeLimit(limit) : "No limit",
    };
  });
  return (
    <Card title="What is in it">
      <div className="flex flex-col gap-4">
        {hosting && (
          <p>
            A project with the plan{" "}
            <Link to="/console/plans" className={textLink}>
              {p.planName}
            </Link>
            . What changes in the plan changes for all who have it.
          </p>
        )}
        {plan && (
          <dl className="grid grid-cols-[repeat(auto-fit,minmax(9rem,1fr))] gap-2.5">
            {tiles.map((t) => (
              <div key={t.kind} className="flex flex-col-reverse rounded-lg bg-track px-3.5 py-2.5">
                <dt className="text-fg-muted">{t.name}</dt>
                <dd className="font-semibold">{t.has}</dd>
              </div>
            ))}
          </dl>
        )}
        {p.kind === ProductKind.EXTRA && <p>{extrasText(p.extras)}, for one project.</p>}
        {reselling && (
          <p>
            Being a reseller, with the plan{" "}
            <Link to="/console/resellers" className={textLink}>
              {p.resellerPlanName}
            </Link>
            {resellerPlan && `: ${describeResellerPlan(resellerPlan)}`}.
          </p>
        )}
        {p.kind === ProductKind.OTHER && (
          <p>
            Nothing on a server: it is only on the bill.{" "}
            {p.byHand ? "People do it, and not a program." : "A program does it, and not people."}
          </p>
        )}
        {change && <div>{change}</div>}
      </div>
    </Card>
  );
}

/** What the shop says of it: the name, the words and the prices. */
function AsPeopleSeeIt({ product: p }: { product: Product }) {
  const [one] = p.prices;
  return (
    <section aria-label="As people see it" className="flex flex-col gap-3 rounded-xl bg-track p-5">
      <h2 className="text-lg font-semibold">As people see it</h2>
      <div className="flex flex-col gap-3 rounded-lg border border-line bg-surface p-5">
        <p className="text-lg font-semibold [overflow-wrap:anywhere]">{p.name}</p>
        {p.description && (
          <p className="text-sm whitespace-pre-line text-fg-muted [overflow-wrap:anywhere]">
            {p.description}
          </p>
        )}
        {p.prices.length > 0 && (
          <ul className="text-sm">
            {p.prices.map((x) => (
              <li key={x.id} className={x === one ? "text-base font-semibold" : ""}>
                {priceText(x)}
              </li>
            ))}
          </ul>
        )}
      </div>
      <p className="text-sm text-fg-muted">
        {p.shelf === Shelf.ON_SALE
          ? "In the shop, each reads the prices with the tax of their country."
          : "It is not in the shop now."}
      </p>
    </section>
  );
}

/** Who can get it. It is saved with a button, as the arrow keys go through all of them. */
function WhoCanGetIt({ product: p, canManage }: { product: Product; canManage: boolean }) {
  const client = createClient(ProductService, useTransport());
  const queries = useQueryClient();
  const [chosen, setChosen] = useState<Shelf>();
  const shelf = chosen ?? p.shelf;
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  async function save() {
    setBusy(true);
    setError(undefined);
    try {
      await client.updateProduct({ id: p.id, details: detailsOf(p, { shelf }) });
      await queries.invalidateQueries();
      setChosen(undefined);
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Card title="Who can get it">
      <div className="flex flex-col gap-3">
        {canManage ? (
          <ChoiceGroup<Shelf>
            legend="Who can get it"
            hideLegend
            name="shelf"
            choices={shelves.map((s) => ({ ...s, disabled: busy }))}
            value={shelf}
            onChange={setChosen}
          />
        ) : (
          <p>{shelves.find((s) => s.value === p.shelf)?.hint}</p>
        )}
        {shelf !== p.shelf && (
          <div className="flex flex-wrap gap-2">
            <Button variant="primary" busy={busy} onClick={() => void save()}>
              Save
            </Button>
            <Button disabled={busy} onClick={() => setChosen(undefined)}>
              Cancel
            </Button>
          </div>
        )}
        {error && <Notice tone="danger">{error}</Notice>}
      </div>
    </Card>
  );
}

function Remove({
  product,
  onDone,
  onClose,
}: {
  product: Product;
  onDone: () => Promise<unknown>;
  onClose: () => void;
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
    <Dialog
      open
      onOpenChange={(to) => !to && !busy && onClose()}
      title={`Remove ${product.name}?`}
      description="It goes with all its prices. That works only if nobody has it or had it. To stop selling it, choose Retired."
      footer={
        <>
          <Button variant="danger" busy={busy} onClick={() => void remove()}>
            Remove {product.name}
          </Button>
          <Button onClick={onClose} disabled={busy}>
            Cancel
          </Button>
        </>
      }
    >
      {error && <Notice tone="danger">{error}</Notice>}
    </Dialog>
  );
}
