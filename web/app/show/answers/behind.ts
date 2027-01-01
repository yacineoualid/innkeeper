// SPDX-License-Identifier: AGPL-3.0-only

import {
  PlaceService,
  ProgramService,
  ResellerService,
  TermsService,
  WithdrawalService,
} from "@innkeeper/api";
import { ago, customers, day } from "../house.ts";
import { type Made, made } from "../transport.ts";

/** What of a customer is behind their page, each on a page of its own. */
export function answersBehind(): Made[] {
  return [
    made(PlaceService, { listPlaces: () => ({ places: [], backedUp: true }) }),
    made(ProgramService, {
      listPrograms: () => ({
        customersCan: true,
        most: 20,
        url: "https://panel.example.com/api/v1",
      }),
    }),
    made(ResellerService, { listResellerPlans: () => ({ plans: [] }) }),
    made(WithdrawalService, { listRights: () => ({}), listWithdrawals: () => ({}) }),
    made(TermsService, {
      listAgreements: ({ customerId }) => {
        const c = customers.find((c) => c.id === customerId);
        return {
          terms: [
            {
              termsId: "t1",
              name: "Terms of service",
              holds: { number: 3 },
              agreement: c && {
                number: 3,
                by: c.owner,
                email: c.email,
                at: ago(300 * day),
              },
            },
          ],
        };
      },
    }),
  ];
}
