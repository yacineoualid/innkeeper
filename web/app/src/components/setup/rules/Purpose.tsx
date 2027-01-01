// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { PlanService, Profile, type Setup, SetupService } from "@innkeeper/api";
import { Rule } from "@innkeeper/ui";
import { formatDate } from "../../../lib/format.ts";
import { starterPlans } from "../../../lib/plans.ts";
import { isFor, pagesOfProfile, settingNames } from "../../../lib/settings.ts";
import { useInstallation } from "../../../lib/setup.ts";
import { WholeServer } from "../WholeServer.tsx";
import { Asked } from "./Change.tsx";

/** What the installation is for, and the ways from one's own server to one with customers, and to a shop. */
export function Purpose({ setup, canManage }: { setup: Setup; canManage: boolean }) {
  const features = useInstallation().data?.features ?? [];
  const { profile } = setup;
  const shared = profile === Profile.PERSONAL_SHARED;
  return (
    <Rule
      name={settingNames.purpose[0]}
      holds={isFor(profile)}
      action={
        canManage && (
          <div className="flex flex-wrap gap-2">
            {profile === Profile.PERSONAL_SERVER && <LetIn />}
            {(shared ||
              profile === Profile.COMMERCIAL_SHARED ||
              profile === Profile.COMMERCIAL_SINGLE) && <Sell sells={!shared} />}
            {shared && <GoBack />}
          </div>
        )
      }
      below={shared && <WholeServer canManage={canManage} />}
    >
      {pagesOfProfile(features)}
      {setup.finishedAt && ` It was said on ${formatDate(setup.finishedAt)}.`}
    </Rule>
  );
}

/** Turns a personal server into one with customers (ADR-0035, decision 20). */
function LetIn() {
  const transport = useTransport();
  return (
    <Asked
      label="Let customers in…"
      title="Let customers in"
      yes="Let customers in"
      run={async () => {
        const plans = createClient(PlanService, transport);
        // Those that are there from the last time stay as they are.
        const there = (await plans.listPlans({})).plans.map((p) => p.name);
        for (const { name, description, limits } of starterPlans) {
          if (!there.includes(name)) await plans.createPlan({ name, description, limits });
        }
        await createClient(SetupService, transport).letCustomersIn({ letIn: true });
      }}
    >
      <p>
        The console gets <strong>Customers</strong> and <strong>Plans</strong>, with the plans{" "}
        {starterPlans.map((p) => p.name).join(", ")} to begin with. New projects get a plan, and no
        longer the whole server.
      </p>
      <p>
        Nothing is turned off, and your projects stay as they are. Those that may use the whole
        server are listed here afterwards, so that you can give them limits. You can go back while
        there are no customers.
      </p>
    </Asked>
  );
}

/** And back, while there are no customers. */
function GoBack() {
  const transport = useTransport();
  return (
    <Asked
      label="Back to a personal server…"
      title="Back to a personal server"
      yes="Go back"
      run={() => createClient(SetupService, transport).letCustomersIn({ letIn: false })}
    >
      <p>
        This is possible while there are no customers. Customers and plans are out of sight then.
        Projects that have a plan keep what it says, as limits of their own.
      </p>
    </Asked>
  );
}

/**
 * Turns an installation that has customers into a commercial one, and back while nobody has a
 * product (ADR-0045, decision 21).
 */
function Sell({ sells }: { sells: boolean }) {
  const transport = useTransport();
  return (
    <Asked
      label={sells ? "Stop selling…" : "Sell from this server…"}
      title={sells ? "Stop selling" : "Sell from this server"}
      yes={sells ? "Stop selling" : "Sell from this server"}
      run={() => createClient(SetupService, transport).sellFromHere({ sell: !sells })}
    >
      {sells ? (
        <p>
          This is possible while no customer has a product, and as long as you wrote no bill: bills
          have to be kept for years. What is for selling is out of sight then. Your products, prices
          and terms are kept, as are your customers and their projects.
        </p>
      ) : (
        <>
          <p>
            The menu gets <strong>Money</strong>: products with prices, a shop, your terms, and who
            sells. You can give your customers products from then on.
          </p>
          <p>
            Your customers and their projects stay as they are, and nobody pays anything by this.
            You can go back until you write the first bill.
          </p>
        </>
      )}
    </Asked>
  );
}
