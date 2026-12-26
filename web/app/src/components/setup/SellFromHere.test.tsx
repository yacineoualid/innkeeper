// SPDX-License-Identifier: AGPL-3.0-only

import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import { Profile, SetupService } from "@innkeeper/api";
import { fireEvent, screen, waitFor } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { SellFromHere } from "./SellFromHere.tsx";

function server(calls: boolean[], refuse = false) {
  return createRouterTransport(({ service }) => {
    service(SetupService, {
      sellFromHere: (req) => {
        calls.push(req.sell);
        if (refuse) {
          throw new ConnectError(
            "customers have products (2): end them first",
            Code.FailedPrecondition,
          );
        }
        return {};
      },
    });
  });
}

const button = (name: string) => screen.findByRole("button", { name });

describe("SellFromHere", () => {
  it("says what comes of it, and begins to sell", async () => {
    const calls: boolean[] = [];
    const { container } = renderWithApi(
      <SellFromHere profile={Profile.PERSONAL_SHARED} />,
      server(calls),
    );
    fireEvent.click(await button("Sell from this server…"));
    expect(screen.getByText(/nobody pays anything by this/)).toBeVisible();
    expect(calls).toEqual([]);
    await expectAccessible(container);
    fireEvent.click(await button("Sell from this server"));
    await waitFor(() => expect(calls).toEqual([true]));
  });

  it("stops selling, unless somebody has a product", async () => {
    const calls: boolean[] = [];
    renderWithApi(<SellFromHere profile={Profile.COMMERCIAL_SHARED} />, server(calls, true));
    fireEvent.click(await button("Stop selling…"));
    fireEvent.click(await button("Stop selling"));
    expect(await screen.findByText("Customers have products (2): end them first.")).toBeVisible();
    expect(calls).toEqual([false]);
  });

  it("offers nothing on a personal server, which has no customers", async () => {
    renderWithApi(
      <>
        <SellFromHere profile={Profile.PERSONAL_SERVER} />
        <p>All there is.</p>
      </>,
      server([]),
    );
    expect(await screen.findByText("All there is.")).toBeVisible();
    expect(screen.queryByRole("button")).toBeNull();
  });
});
