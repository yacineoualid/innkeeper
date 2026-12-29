// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { createRouterTransport } from "@connectrpc/connect";
import { BringService, GetInstallationResponseSchema, SetupService } from "@innkeeper/api";
import { fireEvent, screen, waitFor } from "@testing-library/react";
import { expect, it } from "vitest";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { BringSites } from "./BringSites.tsx";

function show(canManage: boolean, features = ["customers"]) {
  const now = { customers: true };
  return renderWithApi(
    <BringSites canManage={canManage} />,
    createRouterTransport(({ service }) => {
      service(SetupService, {
        getInstallation: () =>
          create(GetInstallationResponseSchema, { setupFinished: true, features }),
      });
      service(BringService, {
        readBringSettings: () => now,
        setBringSettings: (r) => {
          now.customers = r.customers;
          return {};
        },
      });
    }),
  );
}

it("lets the host say who brings sites here", async () => {
  const { container } = show(true);
  fireEvent.click(await screen.findByRole("button", { name: "Do it for them instead" }));
  expect(await screen.findByText(/^They cannot\./)).toBeVisible();
  await expectAccessible(container);
  fireEvent.click(screen.getByRole("button", { name: "Let them do it" }));
  expect(await screen.findByText(/^They can:/)).toBeVisible();
});

it("changes nothing for those who only read, and is not there without customers", async () => {
  const { unmount } = show(false);
  expect(await screen.findByText(/^They can:/)).toBeVisible();
  expect(screen.queryByRole("button")).toBeNull();
  unmount();
  const { container } = show(true, []);
  await waitFor(() => expect(container).toBeEmptyDOMElement());
});
