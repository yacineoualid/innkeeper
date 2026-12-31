// SPDX-License-Identifier: AGPL-3.0-only

import { createRouterTransport } from "@connectrpc/connect";
import { HostingService, PeopleService } from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { StepUpProvider } from "../StepUp.tsx";
import { expectAccessible, renderWithApi, signedIn } from "../test-utils.tsx";
import { Places } from "./Places.tsx";

function show(me: Parameters<typeof signedIn>[1], left: unknown[] = []) {
  return renderWithApi(
    <StepUpProvider>
      <Places />
    </StepUpProvider>,
    createRouterTransport(({ service }) => {
      signedIn(service, me);
      service(HostingService, {
        listAccounts: () => ({
          accounts: [
            { id: "p1", name: "bread", customerId: "c1", customerName: "Annas Bakery" },
            { id: "p2", name: "bikes", customerId: "c2", customerName: "Berts Bikes" },
            { id: "p3", name: "home" },
          ],
        }),
      });
      service(PeopleService, {
        leave: (req) => {
          left.push({ customer: req.customerId, project: req.projectId });
          return {};
        },
      });
    }),
  );
}

const annas = { customerId: "c1", name: "Annas Bakery", role: "member" };

describe("Places", () => {
  it("lists customers, and projects where one is a guest, and lets one leave", async () => {
    const left: unknown[] = [];
    show({ customers: [annas], guest: true }, left);
    await screen.findByText("bikes, of Berts Bikes");
    const items = within(screen.getByRole("list")).getAllByRole("listitem");
    expect(items.map((i) => i.textContent)).toEqual([
      "Annas BakeryEverything, but not the billsLeave",
      "bikes, of Berts BikesOnly this project, as a guestLeave",
      "homeOnly this project, as a guestLeave",
    ]);
    fireEvent.click(screen.getByRole("button", { name: "Leave bikes, of Berts Bikes" }));
    expect(screen.getByText(/You lose access at once/)).toBeInTheDocument();
    await expectAccessible();
    fireEvent.click(screen.getByRole("button", { name: "Stay" }));
    expect(left).toEqual([]);
    fireEvent.click(screen.getByRole("button", { name: "Leave Annas Bakery" }));
    fireEvent.click(screen.getByRole("button", { name: "Leave Annas Bakery" }));
    await waitFor(() => expect(left).toEqual([{ customer: "c1", project: "" }]));
  });

  it("shows staff only the customers that they are in", async () => {
    show({ role: "owner", customers: [annas], guest: true });
    expect(await screen.findByText("Annas Bakery")).toBeInTheDocument();
    expect(screen.getAllByRole("listitem")).toHaveLength(1);
  });
});
