// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import { FtpService, GetFtpServerResponseSchema } from "@innkeeper/api";
import { Rules } from "@innkeeper/ui";
import { fireEvent, screen, waitFor } from "@testing-library/react";
import { expect, it } from "vitest";
import { StepUpProvider } from "../StepUp.tsx";
import { expectAccessible, renderWithApi, signedIn } from "../test-utils.tsx";
import { Ftp } from "./Ftp.tsx";

function show({ canManage = true, accounts = 0, host = "host1.example.net", problem = "" } = {}) {
  let on = false;
  return renderWithApi(
    <StepUpProvider>
      <Rules label="What it does">
        <Ftp nodeId="n1" canManage={canManage} />
      </Rules>
    </StepUpProvider>,
    createRouterTransport(({ service }) => {
      signedIn(service);
      service(FtpService, {
        getFtpServer: () =>
          create(GetFtpServerResponseSchema, { on, accounts, host, problem: on ? problem : "" }),
        setFtpServer: (r) => {
          if (r.on && !host) {
            throw new ConnectError(
              "the server has no host name of its own",
              Code.FailedPrecondition,
            );
          }
          on = r.on;
          return {};
        },
      });
    }),
  );
}

it("turns FTP on and off", async () => {
  const { container } = show({ accounts: 2, problem: "Port 21 is taken." });
  const box = await screen.findByRole("switch", { name: "Let projects have FTP accounts" });
  expect(box).not.toBeChecked();
  expect(screen.getByText("It is off")).toBeVisible();
  expect(screen.getByText(/2 accounts on this server, and nobody can use them/)).toBeVisible();
  fireEvent.click(box);
  expect(await screen.findByText("host1.example.net")).toBeVisible();
  expect(box).toBeChecked();
  expect(screen.getByText("Port 21 is taken.")).toBeVisible();
  await expectAccessible(container);
  fireEvent.click(box);
  await waitFor(() => expect(box).not.toBeChecked());
});

it("says why it cannot be on, and leaves it to those who may", async () => {
  const nameless = show({ host: "" });
  fireEvent.click(await screen.findByRole("switch"));
  expect(await screen.findByText(/no host name of its own/)).toBeVisible();
  nameless.unmount();
  show({ canManage: false });
  expect(await screen.findByRole("switch")).toBeDisabled();
});
