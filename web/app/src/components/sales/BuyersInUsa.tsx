// SPDX-License-Identifier: AGPL-3.0-only

import { useMutation } from "@connectrpc/connect-query";
import { GatewayService, type MissingReport, type ReadGatewayResponse } from "@innkeeper/api";
import { Button, Dialog, Notice, textLink } from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { errorMessage } from "../../lib/errors.ts";
import type { TaxRule } from "../../lib/taxes.ts";

const outside = (href: string, text: string) => (
  <a href={href} target="_blank" rel="noreferrer" className="underline underline-offset-4">
    {text}
  </a>
);

/** What holds for buyers in the USA, in a sentence (ADR-0049, decision 23). */
export function usTaxes({ gateway: g }: ReadGatewayResponse): TaxRule {
  if (!g?.saysUsTaxes) {
    return {
      holds: "They pay no tax, unless you enter a rate",
      means: "Each state, county and city there has a tax of its own. Stripe can say what it is.",
    };
  }
  return {
    holds: "Stripe says what each of them pays",
    means:
      g.usStates.length > 0
        ? `You are registered in ${g.usStates.join(", ")}. In other states, there is no tax on your bills.`
        : "You are registered in no state there yet, so there is no tax on your bills.",
  };
}

/** The window in which one has Stripe say the taxes for buyers in the USA, or not. */
export function UsTaxesWindow({
  gateway,
  canManage,
  onClose,
}: {
  gateway: ReadGatewayResponse;
  canManage: boolean;
  onClose: () => void;
}) {
  const queries = useQueryClient();
  const set = useMutation(GatewayService.method.setUsTaxes, {
    onSuccess: async () => {
      await queries.invalidateQueries();
      onClose();
    },
  });
  const g = gateway.gateway;
  const on = g?.saysUsTaxes ?? false;
  return (
    <Dialog
      open
      onOpenChange={(to) => !to && !set.isPending && onClose()}
      title="Buyers in the USA"
      description="Each state, county and city there has a tax of its own, and some of them tax hosting. With Stripe Tax, Stripe says for each bill what it is."
      footer={
        <>
          {g && canManage && (
            <Button
              variant={on ? "secondary" : "primary"}
              busy={set.isPending}
              onClick={() => set.mutate({ on: !on })}
            >
              {on ? "Turn it off" : "Have Stripe say the taxes"}
            </Button>
          )}
          <Button onClick={onClose} disabled={set.isPending}>
            {g && canManage ? "Cancel" : "Close"}
          </Button>
        </>
      }
    >
      <div className="flex flex-col gap-4 text-sm">
        {!g && (
          <p>
            For that, connect Stripe first, under{" "}
            <Link
              to="/console/sales/{-$section}"
              params={{ section: "ways-to-pay" }}
              className={textLink}
            >
              Ways to pay
            </Link>
            . Until then, enter the rates of your state as rates of your own, if you have to charge
            its tax.
          </p>
        )}
        {g && !on && (
          <p>
            Stripe takes about half a dollar for each bill in a state where you are registered,
            however it is paid. Before you turn it on, enter your firm's address and those states{" "}
            {outside("https://dashboard.stripe.com/tax/registrations", "at Stripe")}. Whether you
            have to register somewhere is a question for a tax adviser. Stripe tells you when your
            sales in a state come near its limit.
          </p>
        )}
        {on && (
          <>
            <p>
              Stripe says the tax for each bill, and it comes on top of the price. The states are{" "}
              {outside("https://dashboard.stripe.com/tax/registrations", "at Stripe")}, and so is
              the report for them.
            </p>
            {!g?.real && (
              <Notice tone="warning">
                The key is one for tests: only the customer who tries it has these taxes.
              </Notice>
            )}
            <p className="text-fg-muted">
              If Stripe does not answer, no bill is written, and Innkeeper tries it again: a bill
              does not change once it is there.
            </p>
          </>
        )}
        {set.error && <Notice tone="danger">{errorMessage(set.error)}</Notice>}
      </div>
    </Dialog>
  );
}

/** Bills that are not in the report for the states, as Stripe did not take them. */
export function MissingInReport({ reports }: { reports: MissingReport[] }) {
  return (
    <Notice tone="warning" title="Missing in the report at Stripe">
      <p>Stripe did not take these. Look at them before you tell a state what you owe.</p>
      <ul aria-label="Missing in the report at Stripe" className="mt-2 flex flex-col gap-1">
        {reports.map((r) => (
          <li key={r.invoiceId}>
            {r.customerId ? (
              <Link
                to="/console/bills/$customerId/$invoiceId"
                params={{ customerId: r.customerId, invoiceId: r.invoiceId }}
                className="font-medium underline underline-offset-4"
              >
                {r.invoiceNumber}
              </Link>
            ) : (
              r.invoiceNumber
            )}
            : {r.problem}
          </li>
        ))}
      </ul>
    </Notice>
  );
}
