// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  type InvoiceDetails,
  InvoiceKind,
  InvoiceState,
  type Way,
  WayResult,
  WayService,
} from "@innkeeper/api";
import { Button, buttonClasses, Card, Notice } from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatDate } from "../../lib/format.ts";
import { moneyText } from "../../lib/money.ts";
import { wayName } from "../../lib/ways.ts";
import { CopyField } from "../panel/CopyField.tsx";
import { PayCodePicture } from "./PayCodePicture.tsx";

/** How a customer pays a bill: by itself, by card and in other ways, or with a transfer. */
export function HowToPay({
  details: d,
  customerId,
}: {
  details: InvoiceDetails;
  customerId: string;
}) {
  const i = d.invoice;
  const bank = d.parties?.seller?.bank;
  const open = i?.state === InvoiceState.OPEN || i?.state === InvoiceState.OVERDUE;
  // Whoever may not change it is not asked: then they pay on the page.
  const { data } = useQuery(
    WayService.method.readWay,
    { customerId },
    { enabled: open && d.payUrl !== "" },
  );
  if (!i || !open || i.kind === InvoiceKind.CREDIT_NOTE) return null;
  if (i.movingSince) {
    return (
      <Notice tone="info" title="Your payment is on its way">
        Since {formatDate(i.movingSince)}. It can take some days, and you need not do anything.
      </Notice>
    );
  }
  if (!d.payUrl && !bank?.number) return null;
  const sum = i.owed ? moneyText(i.owed) : "";
  return (
    <Card title="How to pay">
      <div className="flex flex-col gap-4">
        {d.takenOn && d.way && (
          <Notice tone="info" title="It is paid by itself">
            {sum} will be taken from your {wayName(d.way)} on {formatDate(d.takenOn)}. You need not
            do anything.
          </Notice>
        )}
        {d.payUrl && data?.way && (
          <PayNow
            customerId={customerId}
            invoiceId={i.id}
            way={data.way}
            sum={sum}
            url={d.payUrl}
          />
        )}
        {d.payUrl && (
          <div>
            {/* A page of its own, with rules of its own for the browser (ADR-0049). */}
            <a
              href={d.payUrl}
              className={buttonClasses({ variant: data?.way ? "secondary" : "primary" })}
            >
              {data?.way ? "Pay in another way" : `Pay ${sum} by card or in another way`}
            </a>
          </div>
        )}
        {bank?.number && !d.takenOn && <Transfer details={d} or={d.payUrl !== ""} />}
      </div>
    </Card>
  );
}

const said: Record<WayResult, string> = {
  [WayResult.UNSPECIFIED]: "",
  [WayResult.PAID]: "",
  [WayResult.MOVING]: "",
  [WayResult.ASKED]: "Your bank wants to see you before it pays. Choose “Confirm at your bank”.",
  [WayResult.REFUSED]: "Your bank refused. Pay in another way.",
  [WayResult.LATER]:
    "There is no answer yet. Look again in some minutes: you need not do anything.",
};

/** Pays with the way that is kept, without another page. */
function PayNow({
  customerId,
  invoiceId,
  way,
  sum,
  url,
}: {
  customerId: string;
  invoiceId: string;
  way: Way;
  sum: string;
  url: string;
}) {
  const client = createClient(WayService, useTransport());
  const queries = useQueryClient();
  const [busy, setBusy] = useState(false);
  const [result, setResult] = useState<WayResult>();
  const [error, setError] = useState<string>();
  async function pay() {
    setBusy(true);
    setError(undefined);
    try {
      const r = await client.payWithWay({ customerId, invoiceId });
      setResult(r.result);
      await queries.invalidateQueries();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <div className="flex flex-col gap-3">
      {result !== undefined && said[result] && (
        <Notice tone={result === WayResult.REFUSED ? "danger" : "info"}>{said[result]}</Notice>
      )}
      {error && <Notice tone="danger">{error}</Notice>}
      {result === WayResult.ASKED ? (
        <div>
          <a href={url} className={buttonClasses({ variant: "primary" })}>
            Confirm at your bank
          </a>
        </div>
      ) : (
        <div>
          <Button variant="primary" busy={busy} onClick={() => void pay()}>
            Pay {sum} now with your {wayName(way)}
          </Button>
        </div>
      )}
    </div>
  );
}

/** What a customer enters at their bank to pay a bill. */
function Transfer({ details: d, or }: { details: InvoiceDetails; or: boolean }) {
  const i = d.invoice;
  const seller = d.parties?.seller;
  const bank = seller?.bank;
  if (!i || !bank) return null;
  return (
    <>
      <p className="text-sm">
        {or ? "Or transfer " : "Transfer "}
        <strong>{i.owed && moneyText(i.owed)}</strong>
        {i.dueOn && ` by ${formatDate(i.dueOn)}`} to {bank.holder || seller?.name}
        {bank.bankName && `, ${bank.bankName}`}. With the reference, your host finds it at once.
      </p>
      <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
        <CopyField label="Account" caption="Account" value={bank.number} />
        {bank.bankCode && (
          <CopyField label="Bank code or BIC" caption="Bank code or BIC" value={bank.bankCode} />
        )}
        <CopyField label="Reference" caption="Reference" value={i.reference} />
      </div>
      {d.payCode && (
        <div className="flex flex-col gap-2">
          <p className="text-sm">Or scan this with your banking app:</p>
          <PayCodePicture code={d.payCode} />
        </div>
      )}
    </>
  );
}
