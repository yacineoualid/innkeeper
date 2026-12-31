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
export function whatItIs(s: Subscription): string {
  if (s.kind === ProductKind.HOSTING) return `The place for a project with the plan ${s.planName}`;
  if (s.kind === ProductKind.EXTRA) return extrasText(s.extras);
  if (s.kind === ProductKind.RESELLING) {
    return `Being a reseller, with customers of one's own: the plan ${s.resellerPlanName}`;
  }
  return s.productDescription;
}

/** What it costs, less a voucher, and what comes of it: how long it is billed, when it ends, and another price. */
export function PriceAndTime({
  subscription: s,
  staff = false,
}: {
  subscription: Subscription;
  staff?: boolean;
}) {
  return (
    <>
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
      <Less subscription={s} />
      <Ends subscription={s} />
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
    </>
  );
}

/** What somebody pays less, with a voucher. */
export function Less({ subscription: s }: { subscription: Subscription }) {
  if (!s.discount || s.endedAt) return null;
  return (
    <p>
      {offText(s.discount)} with {s.discount.code}
      {s.discount.pays?.gross && `, so ${moneyText(s.discount.pays.gross)}`},{" "}
      {forHowLong(s.discount.periodsLeft, s.price?.period)}
    </p>
  );
}

/** The last day of something that ends, and what comes then. */
export function Ends({ subscription: s }: { subscription: Subscription }) {
  if (!s.endsOn || s.endedAt) return null;
  return (
    <p className="font-medium">
      {s.becomes
        ? `Until ${formatDate(s.endsOn)}, and then ${s.becomes}`
        : `Ends on ${formatDate(s.endsOn)}`}
      {s.endsWith && ", with the hosting of its project"}
    </p>
  );
}

/** For which project it is, or that none is in it yet. */
export function ItsProject({ subscription: s }: { subscription: Subscription }) {
  const hosting = s.kind === ProductKind.HOSTING;
  if (!s.projectName) {
    return hosting && !s.endedAt ? <p className="text-fg-muted">No project is in it yet.</p> : null;
  }
  return (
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
  );
}

/** Something that a customer has, in a list: for the staff, and what a customer had (ADR-0045). */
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
  return (
    <li className="flex flex-col gap-3 py-3">
      <div className="flex min-w-0 flex-col gap-1 text-sm">
        <p className="text-base font-medium break-words">{s.productName}</p>
        {what && <p>{what}</p>}
        <ItsProject subscription={s} />
        <PriceAndTime subscription={s} staff={staff} />
      </div>
      {children}
    </li>
  );
}
