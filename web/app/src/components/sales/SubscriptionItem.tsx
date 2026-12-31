// SPDX-License-Identifier: AGPL-3.0-only

import { OfferState, ProductKind, type Subscription } from "@innkeeper/api";
import { Link } from "@tanstack/react-router";
import type { ReactNode } from "react";
import { formatDate, formatTime } from "../../lib/format.ts";
import { moneyText } from "../../lib/money.ts";
import { extrasText, paysText, priceText } from "../../lib/sales.ts";
import { forHowLong, offText } from "../../lib/vouchers.ts";
import { OfferLine } from "./Offer.tsx";

/** What a subscription is, in a line. */
function whatItIs(s: Subscription): string {
  if (s.kind === ProductKind.HOSTING) return `The place for a project with the plan ${s.planName}`;
  if (s.kind === ProductKind.EXTRA) return extrasText(s.extras);
  if (s.kind === ProductKind.RESELLING) {
    return `Being a reseller, with customers of one's own: the plan ${s.resellerPlanName}`;
  }
  return s.productDescription;
}

/** Something that a customer has, for the customer and for the staff (ADR-0045). */
export function SubscriptionItem({
  subscription: s,
  children,
  staff = false,
}: {
  subscription: Subscription;
  /** The customer has a question of their own about another price. */
  staff?: boolean;
  /** What can be done with it. */
  children?: ReactNode;
}) {
  const what = whatItIs(s);
  const hosting = s.kind === ProductKind.HOSTING;
  return (
    <li className="flex flex-col gap-3 py-3">
      <div className="flex min-w-0 flex-col gap-1 text-sm">
        <p className="text-base font-medium break-words">{s.productName}</p>
        {what && <p>{what}</p>}
        {s.price && (
          <p>
            {paysText(s)}
            {s.agreed && (
              <span className="text-fg-muted">
                {" "}
                · agreed{s.agreedBy && ` by ${s.agreedBy}`}, instead of {priceText(s.price)}
              </span>
            )}
          </p>
        )}
        {s.discount && !s.endedAt && (
          <p>
            {offText(s.discount)} with {s.discount.code}
            {s.discount.pays?.gross && `, so ${moneyText(s.discount.pays.gross)}`},{" "}
            {forHowLong(s.discount.periodsLeft, s.price?.period)}
          </p>
        )}
        {s.projectName ? (
          <p>
            {hosting ? "Project: " : "For the project "}
            {s.projectRemoved ? (
              `${s.projectName}, which was removed`
            ) : (
              <Link
                to="/panel/projects/$projectId/{-$section}/{-$item}/{-$part}"
                params={{ projectId: s.projectId }}
                className="underline underline-offset-4"
              >
                {s.projectName}
              </Link>
            )}
          </p>
        ) : (
          hosting && !s.endedAt && <p className="text-fg-muted">No project is in it yet.</p>
        )}
        {s.endsOn && !s.endedAt && (
          <p className="font-medium">
            {s.becomes
              ? `Until ${formatDate(s.endsOn)}, and then ${s.becomes}`
              : `Ends on ${formatDate(s.endsOn)}`}
            {s.endsWith && ", with the hosting of its project"}
          </p>
        )}
        {s.billedTo && !s.endedAt && !s.endsOn && (
          <p>
            Billed until {formatDate(s.billedTo)}
            {s.renews && <span className="text-fg-muted"> · it renews by itself</span>}
          </p>
        )}
        {!s.endedAt && !s.endsOn && (staff || s.offer?.state !== OfferState.ASKED) && (
          <OfferLine subscription={s} />
        )}
        <p className="text-xs text-fg-muted">
          Since {formatTime(s.startedAt)}
          {s.endedAt && `, until ${formatTime(s.endedAt)}`}
        </p>
      </div>
      {children}
    </li>
  );
}
