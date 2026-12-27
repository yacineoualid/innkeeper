// SPDX-License-Identifier: AGPL-3.0-only

import { type InvoiceDetails, type PayTry, PayTryState } from "@innkeeper/api";
import { Badge, Card, type Tone } from "@innkeeper/ui";
import { formatTime, sentence } from "../../lib/format.ts";
import { moneyText } from "../../lib/money.ts";
import { CopyField } from "../panel/CopyField.tsx";

const states: Record<PayTryState, { label: string; tone: Tone }> = {
  [PayTryState.UNSPECIFIED]: { label: "Unknown", tone: "neutral" },
  [PayTryState.OPEN]: { label: "Not paid yet", tone: "neutral" },
  [PayTryState.ASKED]: { label: "The bank asks the customer", tone: "info" },
  [PayTryState.MOVING]: { label: "On its way", tone: "info" },
  [PayTryState.PAID]: { label: "Paid", tone: "success" },
  [PayTryState.CANCELLED]: { label: "Over", tone: "neutral" },
  [PayTryState.ODD]: { label: "Not booked", tone: "danger" },
};

/** With what somebody paid, such as "Visa 4242" or "sepa debit 3000". */
export function wayText(t: Pick<PayTry, "wayKind" | "wayBrand" | "wayLast4">): string {
  const name = (t.wayBrand || t.wayKind).replaceAll("_", " ");
  if (!name) return "";
  return `${t.wayBrand ? sentence(name).replace(/\.$/, "") : name} ${t.wayLast4}`.trim();
}

/** For the staff: the link with which a bill can be paid, and what was tried. */
export function PayTries({ details: d }: { details: InvoiceDetails }) {
  if (!d.payUrl && d.tries.length === 0) return null;
  return (
    <Card title="Paying online">
      <div className="flex flex-col gap-4 text-sm">
        {d.payUrl && (
          <CopyField
            label="Link for paying"
            caption="Whoever has this link can pay the bill, without signing in"
            value={d.payUrl}
          />
        )}
        {d.tries.length > 0 && (
          <ul aria-label="What was tried" className="flex flex-col divide-y divide-line">
            {d.tries.map((t) => (
              <li key={`${t.paymentId} ${t.at?.seconds}`} className="flex flex-col gap-1 py-2">
                <span className="flex flex-wrap items-center gap-x-3 gap-y-1">
                  <Badge tone={states[t.state].tone}>{states[t.state].label}</Badge>
                  <span>
                    {t.amount && moneyText(t.amount)}
                    {wayText(t) && `, ${wayText(t)}`}
                    {t.at && `, ${formatTime(t.at)}`}
                    {t.byItself && ", by itself"}
                    {t.trial && ", for trying out"}
                  </span>
                </span>
                {t.refusal && (
                  <span className="text-fg-muted">
                    {t.refusedAt && `${formatTime(t.refusedAt)}: `}
                    {t.refusal}
                  </span>
                )}
                {t.problem && <span className="text-danger-fg">{sentence(t.problem)}</span>}
                {t.paymentId && (
                  <span className="font-mono text-xs break-all text-fg-muted">{t.paymentId}</span>
                )}
              </li>
            ))}
          </ul>
        )}
      </div>
    </Card>
  );
}
