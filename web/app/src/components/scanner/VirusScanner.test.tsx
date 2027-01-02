// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { createRouterTransport } from "@connectrpc/connect";
import { FileCheckService, GetVirusScannerResponseSchema } from "@innkeeper/api";
import { Rules } from "@innkeeper/ui";
import { fireEvent, screen } from "@testing-library/react";
import { expect, it } from "vitest";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { VirusScanner } from "./VirusScanner.tsx";

const scanner = (canManage = true) => (
  <Rules label="What it does">
    <VirusScanner nodeId="n1" canManage={canManage} />
  </Rules>
);

function api(possible: boolean, problem = "") {
  let on = false;
  return createRouterTransport(({ service }) => {
    service(FileCheckService, {
      getVirusScanner: () =>
        create(GetVirusScannerResponseSchema, {
          on,
          possible,
          problem: on ? problem : "",
          signaturesAt: on ? timestampFromDate(new Date("2026-12-26T03:00:00Z")) : undefined,
        }),
      setVirusScanner: (r) => {
        on = r.on;
        return {};
      },
    });
  });
}

it("turns ClamAV on, and says how old its signatures are", async () => {
  const { container } = renderWithApi(scanner(), api(true, "no way there"));
  const box = await screen.findByRole("switch", { name: /Have ClamAV look/ });
  expect(box).not.toBeChecked();
  fireEvent.click(box);
  expect(await screen.findByText(/Its signatures are from/)).toBeVisible();
  expect(screen.getByText("no way there")).toBeVisible();
  expect(box).toBeChecked();
  await expectAccessible(container);
});

it("is not there for a small server, nor for those who may only look", async () => {
  const small = renderWithApi(scanner(), api(false));
  expect(await screen.findByRole("switch")).toBeDisabled();
  expect(screen.getByText(/servers with 4 GB and more/)).toBeVisible();
  small.unmount();
  renderWithApi(scanner(false), api(true));
  expect(await screen.findByRole("switch")).toBeDisabled();
});
