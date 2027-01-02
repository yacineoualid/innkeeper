// SPDX-License-Identifier: AGPL-3.0-only

import { Notice, PageHead, Thing, Things, thingLink } from "@innkeeper/ui";
import { createFileRoute, Link } from "@tanstack/react-router";
import { Webhook } from "lucide-react";
import { CustomersPrograms, Programs } from "../../components/programs/Programs.tsx";
import { can, Permission, useCurrentUser } from "../../lib/session.ts";
import { Feature, useInstallation } from "../../lib/setup.ts";
import { useSide } from "../../lib/side.tsx";

export const Route = createFileRoute("/console/programs")({ component: ProgramsPage });

/** Programs of others that work with the host's things (ADR-0057), or with what a reseller looks after (ADR-0069). */
function ProgramsPage() {
  const me = useCurrentUser().data;
  const side = useSide();
  const customers = useInstallation().data?.features.includes(Feature.Customers) ?? false;
  if (me && !side.can(side.staff ? Permission.StaffManage : Permission.ProgramsManage))
    return <Notice tone="warning">Only owners look after programs.</Notice>;
  return (
    <div className="flex flex-col gap-6">
      <PageHead title="Programs">
        Other programs of yours can work with Innkeeper, such as one for the books, or one that
        watches. Each has a name, a key, and only what you tick.
      </PageHead>
      {me && side.staff && (
        <Programs
          title="Your programs"
          intro="They see what is the host's: all customers and projects, as far as you tick it."
        />
      )}
      {me && !side.staff && (
        <Programs
          resellerId={side.resellerId}
          title="Your programs"
          intro="They do with your customers what you can, as far as you tick it, and see nothing of your host's."
        />
      )}
      {me && side.staff && customers && can(me, Permission.SettingsManage) && <CustomersPrograms />}
      {me && (
        <Things label="More about programs">
          <Thing
            opens
            icon={<Webhook size={20} />}
            quiet
            title={
              <Link to="/console/programs/webhooks" className={thingLink}>
                Webhooks
              </Link>
            }
          >
            Programs can be told when something happens, such as a new customer or a bill that is
            paid.
          </Thing>
        </Things>
      )}
    </div>
  );
}
