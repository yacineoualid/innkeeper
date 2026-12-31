// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  type Balance,
  type Customer,
  InvoiceService,
  type Movement,
  MovementKind,
  PaymentMethod,
  PaymentService,
} from "@innkeeper/api";
import { Button, Card, Checkbox, Field, Notice } from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { useState } from "react";
import { useAsked } from "../../lib/asked.ts";
import { movementNames } from "../../lib/billing.ts";
import { errorMessage } from "../../lib/errors.ts";
import { ForFirm } from "../../lib/firm.tsx";
import { formatDate } from "../../lib/format.ts";
import { moneyText } from "../../lib/money.ts";
import { Permission } from "../../lib/session.ts";
import { Feature, useInstallation } from "../../lib/setup.ts";
import { useSide } from "../../lib/side.tsx";
import { DraftForm } from "./DraftForm.tsx";
import { GiveBackForm } from "./GiveBackForm.tsx";
import { InvoiceTable } from "./InvoiceTable.tsx";
import { MoneyForm } from "./MoneyForm.tsx";
import { OldBills } from "./OldBills.tsx";
import { PaysWith } from "./PaysWith.tsx";

/** How a customer stands, in a sentence for each currency. */
export function BalanceText({ balances, own }: { balances: Balance[]; own?: boolean }) {
  const who = own ? "You owe" : "They owe";
  const has = own ? "You have" : "They have";
  if (balances.length === 0) return <p className="text-sm text-fg-muted">Nothing moved yet.</p>;
  return balances.map((b) => (
    <p key={b.owed?.currency} className="text-sm">
      {b.owed && b.owed.units > 0n ? (
        <>
          {who} <strong>{moneyText(b.owed)}</strong>
          {b.overdue && b.overdue.units > 0n && (
            <span className="font-medium text-danger-fg">
              , of which {moneyText(b.overdue)} should have been paid by now
            </span>
          )}
          .
        </>
      ) : (
        `${who} nothing.`
      )}
      {b.credit && b.credit.units > 0n && ` ${has} ${moneyText(b.credit)} of credit.`}
      {b.credit && b.credit.units < 0n && (
        <>
          {" "}
          {moneyText({ ...b.credit, units: -b.credit.units })} more is owed that belongs to no bill:
          a payment was taken back after it had been paid out.
        </>
      )}
    </p>
  ));
}

/**
 * A customer's bills and payments, for the staff (ADR-0047). They can have bought from another firm here
 * before (ADR-0069), with which something is still open.
 */
export function CustomerAccount({ customer }: { customer: Customer }) {
  const [other, setOther] = useState("");
  return (
    <ForFirm key={other} id={other}>
      <AccountWithFirm customer={customer} other={other} onOther={setOther} />
    </ForFirm>
  );
}

function AccountWithFirm({
  customer,
  other,
  onOther,
}: {
  customer: Customer;
  /** The firm of which this is the account, if they do not buy from it now. */
  other: string;
  onOther: (id: string) => void;
}) {
  const sells = useInstallation().data?.features.includes(Feature.Commerce) ?? false;
  const { can } = useSide();
  const enabled = sells && can(Permission.BillingRead);
  const canManage = can(Permission.SalesManage);
  const at = { customerId: customer.id };
  const navigate = useNavigate();
  const queries = useQueryClient();
  const account = useQuery(PaymentService.method.readAccount, at, { enabled });
  const bills = useQuery(InvoiceService.method.listInvoices, at, { enabled });
  const [doing, setDoing] = useState<"bill" | "payment" | "refund">();
  useAsked("bill", () => setDoing("bill"), enabled && canManage && other === "");
  if (!enabled) return null;
  const error = account.error ?? bills.error;
  const balances = account.data?.balances ?? [];
  const credit = balances.find((b) => (b.credit?.units ?? 0n) > 0n)?.credit;
  const done = async () => {
    await queries.invalidateQueries();
    setDoing(undefined);
  };
  const cancel = () => setDoing(undefined);
  return (
    <>
      <Card title="Bills and payments">
        <div className="flex flex-col gap-4">
          {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
          {other !== "" && (
            <Notice tone="info" title="With a firm from which they do not buy any more">
              <Button onClick={() => onOther("")}>Back to their account now</Button>
            </Notice>
          )}
          {account.data && <BalanceText balances={balances} />}
          {other === "" &&
            account.data?.others.map((o) => (
              <Notice key={o.sellerId} tone="warning" title={`With ${o.sellerName}, from before`}>
                <div className="flex flex-col items-start gap-3">
                  <BalanceText balances={o.balances} />
                  <Button onClick={() => onOther(o.sellerId)}>Look at that account</Button>
                </div>
              </Notice>
            ))}
          {canManage && !doing && (
            <div className="flex flex-wrap gap-2">
              {other === "" && <Button onClick={() => setDoing("bill")}>New bill…</Button>}
              {/* The form begins with what is owed, in the currency of the bills. */}
              <Button disabled={account.isPending} onClick={() => setDoing("payment")}>
                Write a payment down…
              </Button>
              {credit && <Button onClick={() => setDoing("refund")}>Pay credit out…</Button>}
            </div>
          )}
          {doing === "bill" && (
            <DraftForm
              customerId={customer.id}
              onDone={async (saved) => {
                await queries.invalidateQueries();
                await navigate({
                  to: "/console/bills/$customerId/$invoiceId",
                  params: { customerId: customer.id, invoiceId: saved.invoice?.id ?? "" },
                });
              }}
              onCancel={cancel}
            />
          )}
          {doing === "payment" && (
            <MoneyForm
              customerId={customer.id}
              kind="payment"
              credit={balances[0]?.owed}
              onDone={done}
              onCancel={cancel}
            />
          )}
          {doing === "refund" && credit && (
            <GiveBackForm
              customerId={customer.id}
              credit={credit}
              onDone={done}
              onCancel={cancel}
            />
          )}
          {bills.data && bills.data.invoices.length > 0 && (
            <InvoiceTable invoices={bills.data.invoices} label="Bills" area="console" />
          )}
          {account.data && account.data.movements.length > 0 && (
            <details>
              <summary className="cursor-pointer text-sm font-medium">All that moved</summary>
              <ul aria-label="All that moved" className="divide-y divide-line">
                {account.data.movements.map((m) => (
                  <MovementItem
                    key={m.id}
                    movement={m}
                    customerId={canManage ? customer.id : undefined}
                    onChange={() => queries.invalidateQueries()}
                  />
                ))}
              </ul>
            </details>
          )}
        </div>
      </Card>
      {other === "" && <OldBills customerId={customer.id} />}
      {other === "" && (
        <PaysWith
          customerId={customer.id}
          title="How their bills are paid"
          canManage={canManage}
          staff
        />
      )}
    </>
  );
}

/** Something that happened on an account. */
export function MovementItem({
  movement: m,
  customerId,
  onChange,
}: {
  movement: Movement;
  /** Set for those of the staff who may take a payment back. */
  customerId?: string;
  onChange?: () => Promise<unknown>;
}) {
  const transport = useTransport();
  const [asked, setAsked] = useState(false);
  const [why, setWhy] = useState("");
  const [putBack, setPutBack] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  // What came through the payment service goes back there.
  const canTakeBack =
    customerId &&
    m.kind === MovementKind.RECEIVED &&
    !m.takenBack &&
    m.method !== PaymentMethod.ONLINE;

  async function takeBack() {
    if (!customerId) return;
    setBusy(true);
    setError(undefined);
    try {
      await createClient(PaymentService, transport).takeBackPayment({
        customerId,
        movementId: m.id,
        why,
        putBack,
      });
      setAsked(false);
      await onChange?.();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <li className="flex flex-col gap-2 py-2 text-sm">
      <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-1">
        <span className="min-w-0 break-words">
          {m.at && `${formatDate(m.at)} · `}
          {movementNames[m.kind]}
          {m.invoiceNumber && ` ${m.invoiceNumber}`}
          {m.takenBack && " (taken back)"}
          {m.note && <span className="text-fg-muted"> · {m.note}</span>}
          {m.by && <span className="text-fg-muted"> · by {m.by}</span>}
        </span>
        <span className="flex items-center gap-3 tabular-nums">
          {m.amount && m.amount.units !== 0n && moneyText(m.amount)}
          {canTakeBack && !asked && <Button onClick={() => setAsked(true)}>Take back…</Button>}
        </span>
      </div>
      {asked && (
        <form
          aria-label="Take the payment back"
          noValidate
          className="flex flex-col gap-3 rounded-md border border-line p-3"
          onSubmit={(e) => {
            e.preventDefault();
            void takeBack();
          }}
        >
          <Field
            label="Why"
            hint="Such as: the bank took it back, or it was a mistake. The bills that it paid are open again."
            maxLength={300}
            value={why}
            onChange={(e) => setWhy(e.target.value)}
          />
          {m.fromBank && (
            <Checkbox
              label="It was somebody else's: put it back on the list of what came in"
              checked={putBack}
              onChange={(e) => setPutBack(e.target.checked)}
            />
          )}
          {error && <Notice tone="danger">{error}</Notice>}
          <div className="flex flex-wrap gap-2">
            <Button type="submit" variant="danger" busy={busy}>
              Take the payment back
            </Button>
            <Button onClick={() => setAsked(false)} disabled={busy}>
              Cancel
            </Button>
          </div>
        </form>
      )}
    </li>
  );
}
