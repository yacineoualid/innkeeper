// SPDX-License-Identifier: AGPL-3.0-only

import { AuthService, Profile, SetupService } from "@innkeeper/api";
import { Permission } from "../../src/lib/session.ts";
import { type Made, made } from "../transport.ts";
import { asCustomer } from "../visitor.ts";

/** What the owner of a customer may do there, as innkeeper-core says it. */
export const owner: string[] = [
  Permission.HostingRead,
  Permission.HostingManage,
  Permission.BackupsTake,
  Permission.ProjectsMake,
  Permission.BillingRead,
  Permission.BillingManage,
  Permission.PeopleRead,
  Permission.PeopleManage,
  Permission.ProgramsManage,
];

/** What an owner of the installation may do: everything. */
export const staff: string[] = Object.values(Permission);

export function people(): Made[] {
  return [
    made(AuthService, {
      getCurrentUser: () => {
        const c = asCustomer();
        return !c
          ? {
              user: { id: "jonas", email: "jonas@nordlicht.example", name: "Jonas Falk" },
              role: "owner",
              permissions: staff,
              emailConfirmed: true,
              hasPasskey: true,
            }
          : {
              user: { id: c.id, email: c.email, name: c.owner },
              customers: [{ customerId: c.id, name: c.name, role: "owner", permissions: owner }],
              emailConfirmed: true,
              hasPasskey: true,
            };
      },
    }),
    made(SetupService, {
      getInstallation: () => ({
        profile: Profile.COMMERCIAL_SHARED,
        setupFinished: true,
        features: ["commerce", "support", "customers", "resellers", "multi_server"],
      }),
    }),
  ];
}
