// SPDX-License-Identifier: AGPL-3.0-only

import { PeopleService } from "@innkeeper/api";
import { ago, customers, day, hour, minute } from "../house.ts";
import { type Made, made } from "../transport.ts";

const roles = [
  { id: "owner", name: "Owner", description: "Sees and changes all, and says who else may." },
  { id: "member", name: "Member", description: "Sees and changes all of the projects." },
  { id: "read_only", name: "Read-only", description: "Sees all of the projects." },
];

/** Who gets in at Annas Tulips besides Anna, and who is invited. At the others, it is their owner alone. */
export function getsIn(): Made[] {
  let people = [
    {
      user: { id: "tom", email: "tom@annas-tulips.example", name: "Tom Berg" },
      role: "member",
      joinedAt: ago(400 * day),
      lastActiveAt: ago(day),
      emailConfirmed: true,
      sshKeys: [
        { id: "k1", name: "Tom's laptop", projectId: "annas-tulips", project: "annas-tulips" },
      ],
    },
  ];
  let guests = [
    {
      user: { id: "mira-stein", email: "mira@stein.example", name: "Mira Stein" },
      role: "member",
      joinedAt: ago(58 * day),
      lastActiveAt: ago(18 * day),
      emailConfirmed: true,
    },
  ];
  let invited = [
    {
      id: "lea",
      email: "lea@annas-tulips.example",
      role: "read_only",
      inviter: "Anna Berg",
      createdAt: ago(day),
      expiresAt: ago(-6 * day),
      emailedAt: ago(day - minute),
    },
  ];
  let recovery = true;
  const without = <T extends { user: { id: string } }>(all: T[], id: string) =>
    all.filter((p) => p.user.id !== id);
  const roleIs = <T extends { user: { id: string }; role: string }>(
    all: T[],
    id: string,
    role: string,
  ) => all.map((p) => (p.user.id === id ? { ...p, role } : p));
  return [
    made(PeopleService, {
      listPeople: (r) => {
        const c = customers.find((x) => x.id === r.customerId || x.project === r.projectId);
        const annas = c?.id === "annas-tulips";
        return {
          customerName: c?.name,
          people: [
            {
              user: { id: c?.id, email: c?.email, name: c?.owner },
              role: "owner",
              joinedAt: ago((c?.days ?? 0) * day),
              lastActiveAt: ago(3 * minute),
              emailConfirmed: true,
            },
            ...(annas ? people : []),
          ],
          guests:
            annas && guests.length > 0
              ? [{ projectId: "annas-tulips", project: "annas-tulips", people: guests }]
              : [],
          invitations: annas ? invited : [],
          roles,
          guestRoles: roles.slice(1),
          emails: true,
          emailRecovery: recovery,
        };
      },
      invitePerson: (r) => {
        const next = {
          id: r.email,
          email: r.email,
          role: r.role,
          inviter: "Anna Berg",
          createdAt: ago(0),
          expiresAt: ago(-7 * day),
          emailedAt: ago(0),
        };
        invited = [...invited.filter((i) => i.email !== r.email), next];
        return { invitation: next };
      },
      cancelInvitation: (r) => {
        invited = invited.filter((i) => i.id !== r.id);
        return {};
      },
      changeRole: (r) => {
        if (r.projectId) guests = roleIs(guests, r.userId, r.role);
        else people = roleIs(people, r.userId, r.role);
        return {};
      },
      removePerson: (r) => {
        if (r.projectId) guests = without(guests, r.userId);
        else people = without(people, r.userId);
        return {};
      },
      sendRecovery: () => ({}),
      setEmailRecovery: (r) => {
        recovery = r.on;
        return {};
      },
      listLooks: () => ({
        looks: [
          {
            id: "l1",
            name: "Jonas Falk",
            reason: "Your question “Mail does not arrive”",
            beganAt: ago(8 * day + 2 * hour),
            endsAt: ago(8 * day + 2 * hour - 7 * minute),
          },
        ],
      }),
    }),
  ];
}
