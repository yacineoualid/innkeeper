// SPDX-License-Identifier: AGPL-3.0-only

import { createRouterTransport } from "@connectrpc/connect";
import { act, fireEvent, screen, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { actionDelayMs, Checkout } from "./Checkout.tsx";
import { searchDelayMs } from "./DomainStep.tsx";
import { provisioningStepMs } from "./Provisioning.tsx";

const transport = createRouterTransport(() => {});

async function renderCheckout() {
  renderWithApi(<Checkout />, transport);
  await screen.findByRole("heading", { name: "Order hosting" });
}

function type(label: string, value: string) {
  fireEvent.change(screen.getByLabelText(label), { target: { value } });
}

afterEach(() => {
  vi.useRealTimers();
});

describe("Checkout", () => {
  it("says it is a prototype and passes axe", async () => {
    await renderCheckout();
    expect(screen.getByText("Prototype with sample data")).toBeInTheDocument();
    await expectAccessible();
  });

  it("keeps the summary up to date", async () => {
    await renderCheckout();
    // Pro, yearly: ten months at €9, with French VAT.
    expect(screen.getByText("Due today: €108.00")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Pay €108.00" })).toBeInTheDocument();

    fireEvent.click(screen.getByRole("radio", { name: "Monthly" }));
    expect(screen.getByText("Due today: €10.80")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("radio", { name: "Business" }));
    expect(screen.getByText("Due today: €22.80")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("checkbox", { name: "Off-site backups" }));
    expect(screen.getByText("Due today: €26.40")).toBeInTheDocument();
  });

  it("shows an add-on the plan includes as included", async () => {
    await renderCheckout();
    const priority = screen.getByRole("checkbox", { name: "Priority support" });
    expect(priority).toBeEnabled();
    fireEvent.click(screen.getByRole("radio", { name: "Business" }));
    expect(priority).toBeDisabled();
    expect(priority).toBeChecked();
    expect(priority).toHaveAccessibleDescription("Answers within an hour. Included in Business.");
  });

  it("charges the buyer's country's VAT, and none under the reverse charge", async () => {
    await renderCheckout();
    fireEvent.change(screen.getByLabelText("Country"), { target: { value: "DE" } });
    expect(screen.getByText("VAT (Germany, 19%)")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("switch", { name: "I am buying for a business" }));
    type("VAT number (optional)", "DE 123 456 789");
    expect(screen.getByText("VAT (reverse charge)")).toBeInTheDocument();
    expect(screen.getByText("Due today: €90.00")).toBeInTheDocument();
  });

  it("applies a valid coupon and refuses an unknown one", async () => {
    await renderCheckout();
    type("Coupon code", "NOPE");
    fireEvent.click(screen.getByRole("button", { name: "Apply" }));
    expect(screen.getByLabelText("Coupon code")).toHaveAccessibleDescription(
      "Sample code: WELCOME10. This code is not valid. Check it, or ask whoever gave it to you.",
    );

    type("Coupon code", "welcome10");
    fireEvent.click(screen.getByRole("button", { name: "Apply" }));
    expect(screen.getByText("WELCOME10 applied")).toBeInTheDocument();
    // €90 less 10%, with 20% VAT.
    expect(screen.getByText("Due today: €97.20")).toBeInTheDocument();
  });

  it("searches for a domain and adds the first free one", async () => {
    await renderCheckout();
    vi.useFakeTimers();
    type("Search for a domain", "harbour");
    fireEvent.click(screen.getByRole("button", { name: "Search" }));
    expect(screen.getByText("Searching…")).toBeInTheDocument();
    act(() => vi.advanceTimersByTime(searchDelayMs));

    const results = screen.getByRole("group", { name: "Results for “harbour”" });
    const chosen = within(results)
      .getAllByRole("radio")
      .find((r) => (r as HTMLInputElement).checked);
    expect(chosen).toBeDefined();
    const name = chosen?.getAttribute("value") ?? "";
    expect(screen.getAllByText(name).length).toBeGreaterThan(1); // the choice and the summary
  });

  it("offers other names when one is taken everywhere", async () => {
    await renderCheckout();
    vi.useFakeTimers();
    type("Search for a domain", "google");
    fireEvent.keyDown(screen.getByLabelText("Search for a domain"), { key: "Enter" });
    act(() => vi.advanceTimersByTime(searchDelayMs));
    const ideas = screen.getByRole("group", { name: "“google” is taken: other ideas" });
    expect(within(ideas).getByRole("radio", { name: "google.com" })).toBeDisabled();
    expect(
      within(ideas)
        .getAllByRole("radio")
        .filter((r) => !(r as HTMLInputElement).disabled),
    ).not.toHaveLength(0);
  });

  it("lists what is missing, links to each field, and clears an error once fixed", async () => {
    await renderCheckout();
    fireEvent.click(screen.getByRole("button", { name: "Pay €108.00" }));

    const summary = await screen.findByRole("alert");
    expect(within(summary).getByText("Check these before you pay")).toBeInTheDocument();
    const links = within(summary).getAllByRole("link");
    expect(links.map((l) => l.textContent)).toEqual([
      "Search for a domain and choose one, or decide later.",
      "Enter your email address, such as name@example.com.",
      "Enter your name.",
      "Create a passkey: it is how you sign in.",
      "Accept the terms to continue.",
    ]);
    const email = screen.getByLabelText("Email");
    expect(email).toHaveAttribute("aria-invalid", "true");

    fireEvent.click(within(summary).getByRole("link", { name: /email address/ }));
    expect(email).toHaveFocus();

    type("Email", "sam@example.com");
    expect(email).not.toHaveAttribute("aria-invalid");
    expect(within(summary).queryByText(/email address/)).toBeNull();
    await expectAccessible();
  });

  it("takes an order to the provisioning screen and into the panel", async () => {
    await renderCheckout();
    vi.useFakeTimers();
    fireEvent.click(screen.getByRole("radio", { name: "Decide later" }));
    type("Email", "sam@example.com");
    type("Full name", "Sam Rivera");
    fireEvent.click(screen.getByRole("button", { name: "Create a passkey" }));
    act(() => vi.advanceTimersByTime(actionDelayMs));
    expect(screen.getByText("Passkey created on this device.")).toBeInTheDocument();
    fireEvent.click(
      screen.getByRole("checkbox", {
        name: "I accept the terms of service and the privacy policy.",
      }),
    );

    fireEvent.click(screen.getByRole("button", { name: "Pay €108.00" }));
    expect(screen.queryByRole("alert")).toBeNull();
    act(() => vi.advanceTimersByTime(actionDelayMs));

    const heading = screen.getByRole("heading", { name: "Your site is being prepared" });
    expect(heading).toHaveFocus();
    expect(screen.getByText(/We sent the receipt to sam@example.com/)).toBeInTheDocument();
    expect(screen.getByText("Giving your site a temporary address")).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Go to your panel" })).toBeNull();

    // Each step starts once the one before has rendered.
    for (let step = 0; step < 4; step++) act(() => vi.advanceTimersByTime(provisioningStepMs));
    expect(screen.getByRole("heading", { name: "Your site is ready" })).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Go to your panel" })).toHaveAttribute(
      "href",
      "/panel",
    );
    expect(screen.getByText("All steps are done.")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Place another sample order" }));
    expect(screen.getByRole("heading", { name: "Order hosting" })).toBeInTheDocument();
    expect(screen.getByLabelText("Email")).toHaveValue("");
  });
});
