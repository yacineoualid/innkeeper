// SPDX-License-Identifier: AGPL-3.0-only

import {
  AuthService,
  HostingModel,
  Profile,
  Purpose,
  SetupService,
  SetupStep,
} from "@innkeeper/api";
import { Permission } from "../../src/lib/session.ts";
import { ago, day } from "../house.ts";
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
        profile: Profile.COMMERCIAL_SINGLE,
        setupFinished: true,
        features: ["commerce", "support", "customers", "resellers"],
      }),
      getSetup: () => ({
        setup: {
          profile: Profile.COMMERCIAL_SINGLE,
          finishedAt: ago(1100 * day),
          answers: {
            language: "en",
            purpose: Purpose.COMMERCIAL,
            hostingModel: HostingModel.SHARED,
            identity: { hostname: "panel.nordlicht.example" },
            email: { host: "smtp.nordlicht.example", port: 587, sender: "panel@nordlicht.example" },
            done: [
              SetupStep.PURPOSE,
              SetupStep.HOSTING_MODEL,
              SetupStep.ROLES,
              SetupStep.IDENTITY,
              SetupStep.EMAIL,
              SetupStep.BACKUPS,
            ],
          },
        },
      }),
    }),
  ];
}
