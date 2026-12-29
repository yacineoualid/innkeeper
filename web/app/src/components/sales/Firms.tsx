// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  type Brand,
  BrandService,
  SellerSchema,
  SellerService,
  type SellingFirm,
} from "@innkeeper/api";
import { Button, Card, Notice, SelectField } from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { type FormEvent, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { firmName } from "../../lib/firm.tsx";
import { StepUpCancelled } from "../../lib/stepup.ts";
import { useStepUp } from "../StepUp.tsx";
import { SellerFields } from "./SellerForm.tsx";

/** Which firms sell here, and at which brand which of them does (ADR-0069, decision 10). */
export function Firms({
  firms,
  onChange,
  onAdded,
}: {
  /** All of them, if there are several. */
  firms: SellingFirm[];
  onChange: () => Promise<unknown>;
  /** Somebody added one, with this ID. */
  onAdded: (id: string) => void;
}) {
  const transport = useTransport();
  const queries = useQueryClient();
  const brands = useQuery(BrandService.method.listBrands, {});
  const currencies = useQuery(SellerService.method.listCurrencies);
  const [adding, setAdding] = useState(false);
  const [at, setAt] = useState("");
  // At the first brand, the first firm sells, and at that of a reseller the reseller.
  const others = brands.data?.brands.filter((b) => !b.first && b.resellerId === "") ?? [];
  if (!brands.data)
    return brands.error && <Notice tone="danger">{errorMessage(brands.error)}</Notice>;
  return (
    <Card
      title="Other firms"
      description="Another firm can sell on this server, too, such as one that you bought. It has its own address, products, taxes, bills, books and account with Stripe, and nothing is added up over two."
    >
      <div className="flex flex-col gap-5">
        {others.length === 0 ? (
          <p>
            People know whom they buy from by the address.{" "}
            <Link to="/console/brands" className="font-medium underline underline-offset-4">
              Add a brand
            </Link>{" "}
            for the other firm first, with an address of its own.
          </p>
        ) : (
          <>
            {firms.length > 0 && (
              <ul aria-label="Who sells where" className="divide-y divide-line">
                {others.map((b) => (
                  <SoldBy
                    key={b.id}
                    brand={b}
                    firms={firms}
                    onChange={() => Promise.all([onChange(), queries.invalidateQueries()])}
                  />
                ))}
              </ul>
            )}
            {!adding && (
              <div>
                <Button onClick={() => setAdding(true)}>Add another firm…</Button>
              </div>
            )}
          </>
        )}
        {adding && currencies.data && (
          <SellerFields
            label="Another firm"
            button="Add this firm"
            seller={create(SellerSchema)}
            currencies={currencies.data.currencies}
            canManage
            below={
              <SelectField
                label="The brand at which it sells"
                hint="Whoever orders there orders from this firm from then on. That works only while none of the customers there has a product, or owes something."
                value={at}
                onChange={(e) => setAt(e.target.value)}
              >
                <option value="" disabled>
                  Choose…
                </option>
                {others.map((b) => (
                  <option key={b.id} value={b.id}>
                    {b.name}
                  </option>
                ))}
              </SelectField>
            }
            save={async (seller) => {
              const client = createClient(SellerService, transport);
              const res = await client.addSeller({ seller, brandId: at });
              await onChange();
              onAdded(res.seller?.id ?? "");
            }}
            onSaved={async () => {
              setAdding(false);
              setAt("");
              await queries.invalidateQueries();
            }}
            onCancel={() => setAdding(false)}
          />
        )}
      </div>
    </Card>
  );
}

/** Who sells at a brand, and another firm for it. */
function SoldBy({
  brand: b,
  firms,
  onChange,
}: {
  brand: Brand;
  firms: SellingFirm[];
  onChange: () => Promise<unknown>;
}) {
  const transport = useTransport();
  const stepUp = useStepUp();
  const now = firms.find((f) => f.brands.some((x) => x.id === b.id));
  const [open, setOpen] = useState(false);
  const [to, setTo] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();

  async function give(event: FormEvent) {
    event.preventDefault();
    setBusy(true);
    setError(undefined);
    try {
      const client = createClient(SellerService, transport);
      await stepUp(() => client.giveBrand({ brandId: b.id, sellerId: to }));
      setTo("");
      setOpen(false);
      await onChange();
    } catch (e) {
      if (!(e instanceof StepUpCancelled)) setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <li className="flex flex-col gap-3 py-3">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <p className="min-w-0 break-words">
          <span className="font-medium">{firmName(now)}</span> sells at{" "}
          {b.name === firmName(now) ? b.host : `${b.name}, ${b.host}`}
        </p>
        {!open && (
          <Button aria-label={`Another firm for ${b.name}…`} onClick={() => setOpen(true)}>
            Another firm…
          </Button>
        )}
      </div>
      {open && (
        <form
          onSubmit={give}
          aria-label={`Who sells at ${b.name}`}
          className="flex flex-col gap-3 rounded-md border border-line p-3"
        >
          <SelectField
            label={`Who sells at ${b.name} from now on`}
            hint="That works only while none of the customers there has a product, an open order or something to pay. What they entered for their bills is asked again."
            value={to}
            onChange={(e) => setTo(e.target.value)}
          >
            <option value="" disabled>
              Choose…
            </option>
            {firms
              .filter((f) => f.id !== now?.id)
              .map((f) => (
                <option key={f.id} value={f.id}>
                  {firmName(f)}
                </option>
              ))}
          </SelectField>
          {error && <Notice tone="danger">{error}</Notice>}
          <div className="flex flex-wrap gap-2">
            <Button type="submit" disabled={to === ""} busy={busy}>
              Change who sells
            </Button>
            <Button disabled={busy} onClick={() => setOpen(false)}>
              Cancel
            </Button>
          </div>
        </form>
      )}
    </li>
  );
}
