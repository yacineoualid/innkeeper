// SPDX-License-Identifier: AGPL-3.0-only

import { createRouterTransport } from "@connectrpc/connect";
import { SetupService } from "@innkeeper/api";
import { fireEvent, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { fakePasskeys, renderWithApi } from "../test-utils.tsx";
import { FirstRun } from "./FirstRun.tsx";

const server = (needsFirstAdmin: boolean) =>
  createRouterTransport(({ service }) => {
    service(SetupService, { getSetupState: () => ({ needsFirstAdmin }) });
  });

describe("FirstRun", () => {
  it("welcomes, then asks for the main server's administrator", async () => {
    fakePasskeys();
    renderWithApi(<FirstRun token="tok" onCreated={vi.fn()} />, server(true));
    expect(await screen.findByLabelText("Language")).toHaveValue("en");
    fireEvent.click(screen.getByRole("button", { name: "Continue" }));
    expect(screen.getByLabelText("This is the main server")).toBeChecked();
    fireEvent.click(screen.getByRole("button", { name: "Continue" }));
    expect(await screen.findByLabelText("Your name")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Create passkey and continue" })).toBeEnabled();
  });

  it("explains how to add a secondary server, storing nothing", async () => {
    renderWithApi(<FirstRun token="tok" onCreated={vi.fn()} />, server(true));
    fireEvent.click(await screen.findByRole("button", { name: "Continue" }));
    fireEvent.click(screen.getByLabelText("Add this server to an existing Innkeeper"));
    fireEvent.click(screen.getByRole("button", { name: "Continue" }));
    expect(screen.getByText("sudo bash install.sh --join TOKEN")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Back" }));
    expect(screen.getByLabelText("This is the main server")).not.toBeChecked();
  });

  it("goes straight to the explanation without a link or once set up", async () => {
    renderWithApi(<FirstRun token="" onCreated={vi.fn()} />, server(true));
    expect(
      await screen.findByText(/sudo -u innkeeper innkeeper-core setup-url/),
    ).toBeInTheDocument();
  });

  it("says when an administrator exists", async () => {
    renderWithApi(<FirstRun token="tok" onCreated={vi.fn()} />, server(false));
    expect(
      await screen.findByText("This installation already has an administrator."),
    ).toBeInTheDocument();
  });
});
