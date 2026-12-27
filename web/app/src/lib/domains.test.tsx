// SPDX-License-Identifier: AGPL-3.0-only

import { createRouterTransport } from "@connectrpc/connect";
import { OwnDomainService } from "@innkeeper/api";
import { screen, waitFor } from "@testing-library/react";
import { expect, it } from "vitest";
import { renderWithApi, signedIn } from "../components/test-utils.tsx";
import { useHasDomains } from "./domains.ts";

function Says() {
  return <p>{useHasDomains() ? "some" : "none"}</p>;
}

/** Shows whether somebody has domains, and returns for which customers that was asked. */
function show(me: Parameters<typeof signedIn>[1], having: string[]) {
  const asked: string[] = [];
  renderWithApi(
    <Says />,
    createRouterTransport(({ service }) => {
      signedIn(service, me);
      service(OwnDomainService, {
        listOwnDomains: (r) => {
          asked.push(r.customerId);
          return { domains: having.includes(r.customerId) ? [{ id: "d1" }] : [] };
        },
      });
    }),
  );
  return asked;
}

const customers = [
  { customerId: "c1", permissions: ["billing.read"] },
  { customerId: "c2", permissions: ["billing.read"] },
  { customerId: "c3", permissions: ["hosting.read"] },
];

it("finds the domains of all for whom somebody pays", async () => {
  const asked = show({ customers }, ["c2"]);
  expect(await screen.findByText("some")).toBeVisible();
  expect(asked.sort()).toEqual(["c1", "c2"]);
});

it("says that there are none", async () => {
  const asked = show({ customers }, []);
  await waitFor(() => expect(asked).toHaveLength(2));
  expect(screen.getByText("none")).toBeVisible();
});

it("asks nothing for the staff", async () => {
  const asked = show({ role: "owner", customers }, ["c1", "c2"]);
  expect(await screen.findByText("none")).toBeVisible();
  // Time for who is signed in, and for what would follow from that.
  await new Promise((r) => setTimeout(r, 100));
  expect(asked).toHaveLength(0);
  expect(screen.getByText("none")).toBeVisible();
});
