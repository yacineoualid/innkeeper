// SPDX-License-Identifier: AGPL-3.0-only

import { createRouterTransport } from "@connectrpc/connect";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { PanelHome } from "./PanelHome.tsx";

const transport = createRouterTransport(() => {});

function renderPanel() {
  return renderWithApi(<PanelHome />, transport);
}

describe("PanelHome", () => {
  it("says it is a prototype and passes axe", async () => {
    renderPanel();
    expect(await screen.findByText("Prototype with sample data")).toBeInTheDocument();
    await expectAccessible();
  });

  it("puts what needs attention first, each with its fix", async () => {
    renderPanel();
    const attention = await screen.findByRole("region", { name: "Needs your attention" });
    expect(within(attention).getByText("Invoice INV-2026-0142 is overdue")).toBeInTheDocument();
    expect(within(attention).getByText("Disk space: 96% used")).toBeInTheDocument();
    expect(within(attention).getByRole("button", { name: "Pay €108.00" })).toBeInTheDocument();
  });

  it("shows usage as meters with the numbers written out", async () => {
    renderPanel();
    const disk = await screen.findByRole("meter", { name: "Disk space" });
    expect(disk).toHaveAttribute("aria-valuetext", "9.6 GB of 10 GB");
    expect(screen.getByText("3, unlimited")).toBeInTheDocument();
  });

  it("switches service from the menu", async () => {
    renderPanel();
    const trigger = await screen.findByRole("button", { name: /Service: Pro hosting/ });
    fireEvent.keyDown(trigger, { key: "Enter" });
    fireEvent.click(await screen.findByRole("menuitemradio", { name: /Starter hosting/ }));
    await waitFor(() =>
      expect(screen.getByRole("button", { name: /Service: Starter hosting/ })).toBeInTheDocument(),
    );
    expect(
      screen.getByText("Static site. HTTPS, deployed from Git 5 days ago"),
    ).toBeInTheDocument();
    expect(screen.getByText("No open tickets")).toBeInTheDocument();
    expect(screen.getByText("Nothing to pay.")).toBeInTheDocument();
    const attention = screen.getByRole("region", { name: "Needs your attention" });
    expect(within(attention).getByText("Databases: all used")).toBeInTheDocument();
    expect(within(attention).queryByText(/overdue/)).toBeNull();
  });

  it("pays an invoice and moves focus to the page heading once its button is gone", async () => {
    renderPanel();
    fireEvent.click(await screen.findByRole("button", { name: "Pay INV-2026-0142" }));
    const dialog = await screen.findByRole("dialog", { name: "Pay invoice INV-2026-0142" });
    expect(dialog).toHaveAccessibleDescription("€108.00 for Pro hosting, yearly.");
    fireEvent.click(within(dialog).getByRole("radio", { name: "SEPA Direct Debit" }));
    fireEvent.click(within(dialog).getByRole("button", { name: "Pay €108.00" }));

    expect(
      await screen.findByText(/Invoice INV-2026-0142 is paid/, {}, { timeout: 2000 }),
    ).toBeInTheDocument();
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(screen.queryByRole("button", { name: "Pay INV-2026-0142" })).toBeNull();
    expect(screen.queryByText("Invoice INV-2026-0142 is overdue")).toBeNull();
    await waitFor(() => expect(screen.getByRole("heading", { name: "Home" })).toHaveFocus());
  });

  it("returns focus to the opener when the payment is cancelled", async () => {
    renderPanel();
    const pay = await screen.findByRole("button", { name: "Pay INV-2026-0157" });
    pay.focus();
    fireEvent.click(pay);
    const dialog = await screen.findByRole("dialog");
    fireEvent.click(within(dialog).getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(pay).toHaveFocus());
  });

  it("marks a next step as done", async () => {
    renderPanel();
    expect(await screen.findByText("0 of 3 done.")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Add passkey" }));
    expect(screen.getByText("1 of 3 done.")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Add passkey" })).toBeNull();
  });

  it("says a feature is not part of the prototype", async () => {
    renderPanel();
    const actions = await screen.findByRole("group", { name: "Quick actions" });
    fireEvent.click(within(actions).getByRole("button", { name: "Create a mailbox" }));
    expect(
      screen.getByText("Creating a mailbox is not part of this prototype."),
    ).toBeInTheDocument();
  });

  it.each([
    ["New customer", "No sites yet"],
    ["Loading", "Loading your services…"],
    ["Error", "Your services could not be loaded"],
  ])("shows the %s state, which passes axe", async (view, text) => {
    renderPanel();
    fireEvent.click(await screen.findByRole("radio", { name: view }));
    expect(screen.getByText(text)).toBeInTheDocument();
    await expectAccessible();
  });

  it("tries again from the error state", async () => {
    renderPanel();
    fireEvent.click(await screen.findByRole("radio", { name: "Error" }));
    fireEvent.click(screen.getByRole("button", { name: "Try again" }));
    expect(screen.getByRole("radio", { name: "Sample customer" })).toBeChecked();
    expect(screen.getByRole("meter", { name: "Disk space" })).toBeInTheDocument();
  });
});
