// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { BrandService, type Customer, type NewPasskeys } from "@innkeeper/api";
import { Button, Card, Notice, SelectField, textLink } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { type FormEvent, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { firmName, useFirms } from "../../lib/firm.tsx";
import { StepUpCancelled } from "../../lib/stepup.ts";
import { useStepUp } from "../StepUp.tsx";
import { Passkeys } from "./Brands.tsx";

/** All brands, if there is more than one: otherwise nobody has to choose. */
export function useAllBrands(enabled = true) {
  const { data } = useQuery(BrandService.method.listBrands, {}, { enabled });
  return data && data.brands.length > 1 ? data.brands : undefined;
}

/** Those of the host itself: a reseller's are for the reseller's customers alone. */
export function useBrands(enabled = true) {
  const own = useAllBrands(enabled)?.filter((b) => b.resellerId === "");
  return own && own.length > 1 ? own : undefined;
}

/** Which brand a customer belongs to, and another one for them (ADR-0067, decision 11). */
export function CustomerBrand({
  customer,
  canManage,
  onChange,
}: {
  customer: Customer;
  canManage: boolean;
  onChange: () => Promise<unknown>;
}) {
  const transport = useTransport();
  const stepUp = useStepUp();
  const brands = useBrands();
  const { firms } = useFirms();
  const [to, setTo] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const [passkeys, setPasskeys] = useState<NewPasskeys>();
  if (!brands) {
    return (
      <Card title="Brand">
        <p>
          All your customers know you by the same name.{" "}
          <Link to="/console/brands" className={textLink}>
            Brands
          </Link>{" "}
          are for a host who has several.
        </p>
      </Card>
    );
  }
  const now = brands.find((b) => b.id === customer.brandId) ?? brands[0];
  const next = brands.find((b) => b.id === to);
  const called = (name = "") => name || "Your own";
  const sells = (id?: string) => firms.find((f) => f.brands.some((b) => b.id === id));
  const from = sells(now?.id);
  const then = sells(next?.id);

  async function give(event: FormEvent) {
    event.preventDefault();
    if (!next) return;
    setBusy(true);
    setError(undefined);
    try {
      const client = createClient(BrandService, transport);
      const res = await stepUp(() =>
        client.giveCustomer({ customerId: customer.id, brandId: next.id }),
      );
      setPasskeys(res.newPasskeys);
      setTo("");
      await onChange();
    } catch (e) {
      if (!(e instanceof StepUpCancelled)) setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Card
      title="Brand"
      description={`${customer.name} knows you as ${called(now?.name)}, at ${now?.host}${from ? `, and buys from ${firmName(from)}` : ""}.`}
    >
      <div className="flex flex-col gap-4">
        {passkeys && <Passkeys of={passkeys} />}
        {canManage && (
          <form onSubmit={give} className="flex flex-col gap-4">
            <SelectField
              label="Give them another"
              value={to}
              onChange={(e) => setTo(e.target.value)}
            >
              <option value="">Leave it</option>
              {brands
                .filter((b) => b.id !== now?.id)
                .map((b) => (
                  <option key={b.id} value={b.id}>
                    {called(b.name)}
                  </option>
                ))}
            </SelectField>
            {next && (
              <Notice tone="warning" title="Passkeys belong to an address">
                From then on, the people of {customer.name} sign in at {next.host}. Their passkeys
                do not work there: each gets an email with a link to make a new one. Their projects
                and sites stay as they are.
              </Notice>
            )}
            {next && from?.id !== then?.id && (
              <Notice tone="warning" title={`They buy from ${firmName(then)} there`}>
                Contracts do not go from one firm to another. So {customer.name} can go once they
                have no product and nothing is owed on either side. Their bills stay with{" "}
                {firmName(from)}, and they can still read them. What they entered for their bills,
                and their card, are asked again.
              </Notice>
            )}
            {error && <Notice tone="danger">{error}</Notice>}
            <div>
              <Button type="submit" disabled={!next} busy={busy}>
                Give them this brand
              </Button>
            </div>
          </form>
        )}
      </div>
    </Card>
  );
}
