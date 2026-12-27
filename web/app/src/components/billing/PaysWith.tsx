// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { type ReadWayResponse, WayService } from "@innkeeper/api";
import { Button, Card, Notice } from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatDate } from "../../lib/format.ts";
import { wayEnds, wayName } from "../../lib/ways.ts";
import { CopyField } from "../panel/CopyField.tsx";

/**
 * With what a customer's bills are paid by themselves (ADR-0049). The customer changes it on a
 * page of its own; the staff get a link for them.
 */
export function PaysWith({
  customerId,
  title = "How your bills are paid",
  canManage,
  staff = false,
}: {
  customerId: string;
  title?: string;
  canManage: boolean;
  staff?: boolean;
}) {
  const { data, error } = useQuery(WayService.method.readWay, { customerId });
  if (error) return <Notice tone="warning">{errorMessage(error)}</Notice>;
  // Without a payment service, there is nothing to choose.
  if (!data || (!data.offered && !data.way)) return null;
  return (
    <Card title={title}>
      <Way customerId={customerId} way={data} canManage={canManage} staff={staff} />
    </Card>
  );
}

function Way({
  customerId,
  way: { way, offered, automatic },
  canManage,
  staff,
}: {
  customerId: string;
  way: ReadWayResponse;
  canManage: boolean;
  staff: boolean;
}) {
  const client = createClient(WayService, useTransport());
  const queries = useQueryClient();
  const [busy, setBusy] = useState("");
  const [asked, setAsked] = useState(false);
  const [error, setError] = useState<string>();
  const [link, setLink] = useState("");
  async function run(what: string, action: () => Promise<unknown>) {
    setBusy(what);
    setError(undefined);
    try {
      await action();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy("");
    }
  }
  const add = () =>
    run("add", async () => {
      const { url } = await client.addWay({ customerId });
      // For the customer, it is a page of its own that runs the payment service's program.
      if (staff) setLink(url);
      else location.assign(url);
    });
  const remove = () =>
    run("remove", async () => {
      await client.removeWay({ customerId });
      setAsked(false);
      await queries.invalidateQueries();
    });
  const [their, them] = staff ? ["their", "They get"] : ["your", "You get"];
  return (
    <div className="flex flex-col gap-3 text-sm">
      {way ? (
        <>
          <p>
            {automatic ? "Each bill is paid by itself with " : "Kept for the bills: "}
            <strong>
              {their} {wayName(way)}
            </strong>
            {automatic ? ", on the day on which it is due." : "."}
            {wayEnds(way) && ` It ends ${wayEnds(way)}.`}
          </p>
          <p className="text-fg-muted">
            {them} each bill before that.
            {way.agreedAt && ` Agreed on ${formatDate(way.agreedAt)}.`}
          </p>
        </>
      ) : (
        <p>
          {staff
            ? "They pay each bill themselves, by transfer or online."
            : "You pay each bill yourself, by transfer or online. If you like, the next ones are paid by themselves, on the day on which they are due."}
        </p>
      )}
      {link && (
        <CopyField
          label="Link for keeping a way to pay"
          caption="Send this link to the customer. It works for a week"
          value={link}
        />
      )}
      {error && <Notice tone="danger">{error}</Notice>}
      {canManage && !asked && (
        <div className="flex flex-wrap gap-2">
          {offered && !link && (
            <Button busy={busy === "add"} onClick={() => void add()}>
              {staff
                ? "Make a link for them…"
                : way
                  ? "Choose another one…"
                  : "Pay them by themselves…"}
            </Button>
          )}
          {way && <Button onClick={() => setAsked(true)}>Stop it…</Button>}
        </div>
      )}
      {asked && way && (
        <div className="flex flex-col gap-3 rounded-md border border-line p-3">
          <p>
            Innkeeper and Stripe forget {their} {wayName(way)}. From then on,{" "}
            {staff ? "they pay" : "you pay"} each bill {staff ? "themselves" : "yourself"}. What is
            on its way already is paid.
          </p>
          <div className="flex flex-wrap gap-2">
            <Button variant="danger" busy={busy === "remove"} onClick={() => void remove()}>
              Stop it
            </Button>
            <Button onClick={() => setAsked(false)}>Cancel</Button>
          </div>
        </div>
      )}
    </div>
  );
}
