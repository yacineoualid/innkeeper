// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { type Product, ProductService, SellerService } from "@innkeeper/api";
import { Button, Dialog, Notice } from "@innkeeper/ui";
import { type FormEvent, useId, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { type PriceDraft, priceDrafts, pricesOf } from "../../lib/sales.ts";
import { PriceFields } from "./PriceFields.tsx";

/** The window in which one says what a product costs from now on (ADR-0045). */
export function PriceForm({
  product,
  onDone,
  onClose,
}: {
  product: Product;
  onDone: () => Promise<unknown>;
  onClose: () => void;
}) {
  const id = useId();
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
      onClose();
    } catch (e) {
      setError(errorMessage(e));
      setBusy(false);
    }
  }
  return (
    <Dialog
      open
      onOpenChange={(to) => !to && !busy && onClose()}
      title={`Prices of ${product.name}`}
      description="A new price is for those who take the product from now on. Whoever has it keeps the price that they took it at."
      footer={
        <>
          <Button type="submit" form={id} variant="primary" busy={busy}>
            Save prices
          </Button>
          <Button onClick={onClose} disabled={busy}>
            Cancel
          </Button>
        </>
      }
    >
      <form
        id={id}
        onSubmit={save}
        noValidate
        aria-label={`Prices of ${product.name}`}
        className="flex flex-col gap-4"
      >
        <PriceFields currencies={currencies} usual={usual} drafts={drafts} onChange={setDrafts} />
        {error && <Notice tone="danger">{error}</Notice>}
      </form>
    </Dialog>
  );
}
