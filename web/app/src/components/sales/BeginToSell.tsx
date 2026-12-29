// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { BrandService, SellerService } from "@innkeeper/api";
import { Button, Card, Notice } from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate } from "@tanstack/react-router";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { useReseller } from "../../lib/resellers.ts";
import { useSide } from "../../lib/side.tsx";
import { StepUpCancelled } from "../../lib/stepup.ts";
import { useStepUp } from "../StepUp.tsx";

const link = "font-medium underline underline-offset-4";

/** For a reseller who may sell to their customers here, and does not yet (ADR-0069, decision 14). */
export function BeginToSell() {
  const { resellerId, name, stopped } = useSide();
  const transport = useTransport();
  const queries = useQueryClient();
  const navigate = useNavigate();
  const stepUp = useStepUp();
  const may = useReseller(resellerId);
  const brands = useQuery(BrandService.method.listBrands, { resellerId });
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const wrong = may.error ?? brands.error;

  async function begin() {
    setBusy(true);
    setError(undefined);
    try {
      await stepUp(() => createClient(SellerService, transport).beginToSell({ resellerId }));
      // They may do more from now on, and the first thing to say is who they are.
      await navigate({ to: "/console/sales/{-$section}", params: { section: "seller" } });
      await queries.invalidateQueries();
    } catch (e) {
      if (!(e instanceof StepUpCancelled)) setError(errorMessage(e));
      setBusy(false);
    }
  }

  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-col gap-1">
        <h1 className="text-2xl font-semibold">Sales</h1>
        <p className="text-fg-muted">
          Have your customers order here, get their bills and pay them, all under your name.
        </p>
      </div>
      {wrong && <Notice tone="danger">{errorMessage(wrong)}</Notice>}
      {!wrong && (!may.data || !brands.data) && <p className="text-fg-muted">Loading…</p>}
      {may.data && brands.data && (
        <Card title="Sell here yourself">
          {!may.data.reseller?.plan?.sells ? (
            <p>Your host does not let you sell here. If you want to, ask them.</p>
          ) : (
            <div className="flex flex-col gap-4">
              <ul className="flex list-disc flex-col gap-2 ps-5">
                <li>
                  You are the seller, and not your host: your customers buy from {name}, and it is
                  your name, your address and your tax number on their bills.
                </li>
                <li>
                  You set the products and prices, connect your own account with Stripe or have them
                  pay to your bank, and look after your taxes, your terms and your books.
                </li>
                <li>
                  Your host does not see what you sell, to whom, and for how much. They do see your
                  customers and their projects, and that one stands still for a bill of yours.
                </li>
                <li>What your host sells you is a matter between you two, as before.</li>
              </ul>
              <p className="text-sm text-fg-muted">
                Bills must be kept for years. So this cannot be taken back once there are some, and
                you still have the books if you are no reseller any more.
              </p>
              {brands.data.brands.length === 0 ? (
                <p>
                  People know whom they buy from by the name and the address.{" "}
                  <Link to="/console/brands" className={link}>
                    Give yourself both
                  </Link>{" "}
                  first.
                </p>
              ) : (
                <div>
                  <Button
                    variant="primary"
                    busy={busy}
                    disabled={stopped}
                    onClick={() => void begin()}
                  >
                    Sell here as {name}
                  </Button>
                </div>
              )}
              {error && <Notice tone="danger">{error}</Notice>}
            </div>
          )}
        </Card>
      )}
    </div>
  );
}
