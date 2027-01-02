// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { WayService } from "@innkeeper/api";
import { Button, Card, Notice } from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { CreditCard, Landmark } from "lucide-react";
import { useState } from "react";
import { errorMessage } from "../../../lib/errors.ts";
import { capital, formatDate } from "../../../lib/format.ts";
import { wayEnds, wayName } from "../../../lib/ways.ts";

/** Leads to the page on which somebody gives a card, or another way to pay: it runs the payment service's program. */
export function useAddWay(customerId: string) {
  const client = createClient(WayService, useTransport());
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  async function go() {
    setBusy(true);
    setError(undefined);
    try {
      const { url } = await client.addWay({ customerId });
      location.assign(url);
    } catch (e) {
      setError(errorMessage(e));
      setBusy(false);
    }
  }
  return { busy, error, go };
}

/** With what a customer's bills are paid by themselves (ADR-0049), or that they pay each one. */
export function HowYouPay({ customerId, canManage }: { customerId: string; canManage: boolean }) {
  const client = createClient(WayService, useTransport());
  const queries = useQueryClient();
  const { data, error: failed } = useQuery(WayService.method.readWay, { customerId });
  const add = useAddWay(customerId);
  const [asks, setAsks] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  if (failed) return <Notice tone="warning">{errorMessage(failed)}</Notice>;
  // Without a payment service, there is nothing to choose.
  if (!data || (!data.offered && !data.way)) return null;
  const { way, offered, automatic } = data;

  async function stop() {
    setBusy(true);
    setError(undefined);
    try {
      await client.removeWay({ customerId });
      setAsks(false);
      await queries.invalidateQueries();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }
  const problem = error ?? add.error;
  const Icon = way?.kind === "card" ? CreditCard : Landmark;
  return (
    <Card title="How you pay">
      <div className="flex flex-col gap-4">
        {way ? (
          <div className="flex items-start gap-3.5">
            <Icon aria-hidden size={24} className="mt-0.5 shrink-0 text-fg-muted" />
            <div className="min-w-0">
              <p className="font-semibold">{capital(wayName(way))}</p>
              <p className="text-fg-muted">
                {wayEnds(way) && `Until ${wayEnds(way)}. `}
                {automatic
                  ? "Each bill is paid by itself, on its last day"
                  : "It is kept for the bills"}
                . You get each one before that.
                {way.agreedAt && ` Agreed on ${formatDate(way.agreedAt)}.`}
              </p>
            </div>
          </div>
        ) : (
          <p className="text-fg-muted">
            You pay each bill yourself, by transfer or online. If you like, the next ones are paid
            by themselves, on their last day.
          </p>
        )}
        {problem && <Notice tone="danger">{problem}</Notice>}
        {canManage && !asks && (
          <div className="flex flex-wrap gap-2.5">
            {offered && (
              <Button busy={add.busy} onClick={() => void add.go()}>
                {way ? "Another way" : "Pay them by themselves"}
              </Button>
            )}
            {way && <Button onClick={() => setAsks(true)}>Stop it…</Button>}
          </div>
        )}
        {asks && way && (
          <div className="flex flex-col gap-3 border-t border-line pt-4">
            <p>
              Innkeeper and Stripe forget your {wayName(way)}. From then on, you pay each bill
              yourself. What is on its way already is paid.
            </p>
            <div className="flex flex-wrap gap-2.5">
              <Button variant="danger" busy={busy} onClick={() => void stop()}>
                Stop it
              </Button>
              <Button disabled={busy} onClick={() => setAsks(false)}>
                Keep it
              </Button>
            </div>
          </div>
        )}
      </div>
    </Card>
  );
}
