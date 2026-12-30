// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import {
  OldBillingService,
  type OldBook,
  type OldProduct,
  OldProductKind,
  OldWord,
} from "@innkeeper/api";
import { Badge, Button, Card, Notice, SelectField } from "@innkeeper/ui";
import {
  choicesFor,
  oldProductKinds,
  oldWords,
  productAnswer,
  productValue,
} from "../../lib/oldBilling.ts";
import { useAction } from "../domains/useAction.ts";

/** What becomes of what the host sells there: decided once, for all who have it. */
export function OldProducts({
  book,
  canManage,
  onChange,
}: {
  book: OldBook;
  canManage: boolean;
  onChange: () => Promise<unknown>;
}) {
  if (book.products.length === 0) return null;
  const list = (products: OldProduct[], name: string) => (
    <ul aria-label={name} className="divide-y divide-line">
      {products.map((p) => (
        <Product key={p.key} product={p} book={book} canManage={canManage} onChange={onChange} />
      ))}
    </ul>
  );
  // Addons are often written by hand, each with a name of its own, and nothing is to be decided.
  const others = book.products.filter(
    (p) => p.kind !== OldProductKind.PRODUCT && p.word !== OldWord.DECIDE,
  );
  const first =
    others.length > 5 ? book.products.filter((p) => !others.includes(p)) : book.products;
  return (
    <Card
      title="What you sell there"
      description="Each product that somebody still has, and what it becomes here. Whoever has it keeps the price that they pay now, whatever the product costs."
    >
      {list(first, "What you sell there")}
      {first !== book.products && (
        <details className="pt-4">
          <summary className="cursor-pointer font-medium text-sm">
            {others.length} addons and lines entered by hand
          </summary>
          {list(others, "Addons and lines entered by hand")}
        </details>
      )}
    </Card>
  );
}

function Product({
  product: p,
  book,
  canManage,
  onChange,
}: {
  product: OldProduct;
  book: OldBook;
  canManage: boolean;
  onChange: () => Promise<unknown>;
}) {
  const client = createClient(OldBillingService, useTransport());
  const { busy, error, run } = useAction(onChange);
  const can = choicesFor(p, book.here);
  const decide = (value: string) =>
    void run("decide", () =>
      client.decideOldProduct({
        key: p.key,
        answer: value === "" ? undefined : { answer: productAnswer(value) },
      }),
    );
  return (
    <li className="flex flex-wrap items-start gap-x-6 gap-y-3 py-4">
      <div className="flex min-w-0 flex-1 basis-64 flex-col gap-1">
        <p className="flex flex-wrap items-center gap-2">
          <span className="break-words font-medium">{p.name || "Without a name"}</span>
          <Badge tone={oldWords[p.word].tone}>{oldWords[p.word].label}</Badge>
        </p>
        <p className="text-fg-muted text-sm">
          {oldProductKinds[p.kind]}, {p.count === 1 ? "one has it" : `${p.count} have it`}
          {p.package && ` · package ${p.package}`}
        </p>
        <p className="text-sm">{p.text}</p>
        {error && <Notice tone="danger">{error}</Notice>}
      </div>
      {canManage && (
        <div className="flex w-full max-w-sm flex-col gap-2">
          <SelectField
            label={`What ${p.name || "it"} becomes`}
            value={productValue(p.answer)}
            disabled={busy !== ""}
            onChange={(e) => decide(e.target.value)}
          >
            {p.word === OldWord.DECIDE && <option value="">Choose…</option>}
            {can.plans.length > 0 && (
              <optgroup label="A new product, with the plan">
                {can.plans.map((c) => (
                  <option key={c.id} value={`planId:${c.id}`}>
                    {c.name}
                  </option>
                ))}
              </optgroup>
            )}
            {can.resellerPlans.length > 0 && (
              <optgroup label="A new product, for resellers with the plan">
                {can.resellerPlans.map((c) => (
                  <option key={c.id} value={`resellerPlanId:${c.id}`}>
                    {c.name}
                  </option>
                ))}
              </optgroup>
            )}
            {can.products.length > 0 && (
              <optgroup label="A product that is here">
                {can.products.map((c) => (
                  <option key={c.id} value={`productId:${c.id}`}>
                    {c.name}
                  </option>
                ))}
              </optgroup>
            )}
            <option value="other">A new product, something else than hosting</option>
            <option value="behind">Nothing: it stays behind</option>
          </SelectField>
          {p.decided && (
            <div>
              <Button
                size="sm"
                aria-label={`As proposed: ${p.name}`}
                disabled={busy !== ""}
                onClick={() => decide("")}
              >
                As proposed
              </Button>
            </div>
          )}
        </div>
      )}
    </li>
  );
}
