// SPDX-License-Identifier: AGPL-3.0-only

import { useMutation, useQuery } from "@connectrpc/connect-query";
import { GatewayService, type MissingReport } from "@innkeeper/api";
import { Button, Card, Notice } from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { errorMessage } from "../../lib/errors.ts";

const outside = (href: string, text: string) => (
  <a href={href} target="_blank" rel="noreferrer" className="underline underline-offset-4">
    {text}
  </a>
);

/** Whether Stripe says the taxes for buyers in the USA (ADR-0049, decision 23). */
export function BuyersInUsa({ canManage }: { canManage: boolean }) {
  const queries = useQueryClient();
  const { data } = useQuery(GatewayService.method.readGateway, {});
  const set = useMutation(GatewayService.method.setUsTaxes, {
    onSuccess: () => queries.invalidateQueries(),
  });
  if (!data) return null;
  const g = data.gateway;
  return (
    <Card
      title="Buyers in the USA"
      description="Each state, county and city there has a tax of its own, and some of them tax hosting. With Stripe Tax, Stripe says for each bill what it is."
    >
      <div className="flex flex-col gap-4 text-sm">
        {!g && (
          <p>
            For that, connect Stripe first, under{" "}
            <Link
              to="/console/sales/{-$section}"
              params={{ section: "ways-to-pay" }}
              className="underline underline-offset-4"
            >
              Ways to pay
            </Link>
            . Until then, enter the rates of your state below, if you have to charge its tax.
          </p>
        )}
        {g && !g.saysUsTaxes && (
          <>
            <p>
              Stripe takes about half a dollar for each bill in a state where you are registered,
              however it is paid. Before you turn it on, enter your firm's address and those states{" "}
              {outside("https://dashboard.stripe.com/tax/registrations", "at Stripe")}. Whether you
              have to register somewhere is a question for a tax adviser. Stripe tells you when your
              sales in a state come near its limit.
            </p>
            {canManage && (
              <div>
                <Button busy={set.isPending} onClick={() => set.mutate({ on: true })}>
                  Have Stripe say the taxes
                </Button>
              </div>
            )}
          </>
        )}
        {g?.saysUsTaxes && (
          <>
            <p>
              Stripe says the tax for each bill, and it comes on top of the price.{" "}
              {g.usStates.length > 0
                ? `You are registered in ${g.usStates.join(", ")}. In other states, there is no tax on your bills.`
                : "You are registered in no state there yet, so there is no tax on your bills."}{" "}
              The states are{" "}
              {outside("https://dashboard.stripe.com/tax/registrations", "at Stripe")}, and so is
              the report for them.
            </p>
            {!g.real && (
              <Notice tone="warning">
                The key is one for tests: only the customer who tries it has these taxes.
              </Notice>
            )}
            <p className="text-fg-muted">
              If Stripe does not answer, no bill is written, and Innkeeper tries it again: a bill
              does not change once it is there.
            </p>
            {canManage && (
              <div>
                <Button busy={set.isPending} onClick={() => set.mutate({ on: false })}>
                  Turn it off
                </Button>
              </div>
            )}
          </>
        )}
        {set.error && <Notice tone="danger">{errorMessage(set.error)}</Notice>}
        {data.missingReports.length > 0 && <Missing reports={data.missingReports} />}
      </div>
    </Card>
  );
}

function Missing({ reports }: { reports: MissingReport[] }) {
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
