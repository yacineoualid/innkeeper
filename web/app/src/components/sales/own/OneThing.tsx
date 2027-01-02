// SPDX-License-Identifier: AGPL-3.0-only

import type { ListRightsResponse, Subscription } from "@innkeeper/api";
import { Aside } from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { ArrowLeftRight, CircleOff, Undo2 } from "lucide-react";
import { useState } from "react";
import { calendarDay } from "../../../lib/format.ts";
import { Opens } from "../../Opens.tsx";
import { ChangeForm, canChange } from "../ChangeIt.tsx";
import { EndIt, goesOn } from "../EndIt.tsx";
import { ItsProject, PriceAndTime, whatItIs } from "../SubscriptionItem.tsx";
import { WithdrawIt } from "../WithdrawIt.tsx";

/** What somebody can do with a thing that they have. */
export type Part = "change" | "end" | "withdraw";

/** Something that a customer has, at the side: what it costs, what comes in its place, and how it ends. */
export function OneThing({
  subscription: s,
  part,
  ...rest
}: {
  customerId: string;
  subscription: Subscription | undefined;
  /** What of it is open at first. */
  part?: Part;
  rights?: ListRightsResponse;
  canManage: boolean;
  onClose: () => void;
}) {
  if (!s) return null;
  return (
    <Aside open title={s.productName} description={whatItIs(s)} onClose={rest.onClose}>
      <Parts key={s.id} subscription={s} part={part} {...rest} />
    </Aside>
  );
}

function Parts({
  customerId,
  subscription: s,
  part,
  rights,
  canManage,
  onClose,
}: {
  customerId: string;
  subscription: Subscription;
  part?: Part;
  rights?: ListRightsResponse;
  canManage: boolean;
  onClose: () => void;
}) {
  const queries = useQueryClient();
  const [open, setOpen] = useState(part);
  const toggle = (what: Part) => () => setOpen(open === what ? undefined : what);
  const right = rights?.rights.find((r) => r.subscriptionId === s.id);
  const keep = () => setOpen(undefined);
  return (
    <>
      <div className="flex flex-col gap-1">
        <ItsProject subscription={s} />
        <PriceAndTime subscription={s} />
      </div>
      {canManage && (canChange(s) || goesOn(s) || right) && (
        <div className="divide-y divide-line border-y border-line">
          {canChange(s) && (
            <Opens
              icon={<ArrowLeftRight size={20} />}
              title="Take another one"
              says="Larger or smaller, in its place"
              open={open === "change"}
              onToggle={toggle("change")}
            >
              <ChangeForm
                customerId={customerId}
                subscription={s}
                onDone={async () => {
                  await queries.invalidateQueries();
                  onClose();
                }}
              />
            </Opens>
          )}
          {right && (
            <Opens
              icon={<Undo2 size={20} />}
              title="Withdraw from it"
              says={`Without a reason${right.until ? `, until ${calendarDay(right.until)}` : ""}`}
              danger
              open={open === "withdraw"}
              onToggle={toggle("withdraw")}
            >
              <WithdrawIt customerId={customerId} subscription={s} rights={rights} onKeep={keep} />
            </Opens>
          )}
          {goesOn(s) && !s.endsWith && (
            <Opens
              icon={<CircleOff size={20} />}
              title={s.endsOn ? "It ends" : "End it"}
              says={
                s.endsOn
                  ? `On ${calendarDay(s.endsOn)}. You can take that back`
                  : "It works until the last day that is paid"
              }
              danger={!s.endsOn}
              open={open === "end"}
              onToggle={toggle("end")}
            >
              <EndIt customerId={customerId} subscription={s} onKeep={keep} />
            </Opens>
          )}
        </div>
      )}
    </>
  );
}
