// SPDX-License-Identifier: AGPL-3.0-only

import { timestampFromMs } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import { CancellationService, type CancelRequest } from "@innkeeper/api";
import { fireEvent, screen, waitFor } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { cancelLanguage, cancelWords } from "../lib/cancelWords.ts";
import { CancelForm } from "./CancelForm.tsx";
import { CancelLink } from "./CancelLink.tsx";
import { expectAccessible, renderWithApi } from "./test-utils.tsx";

function server({ offered = true, language = "de", emailed = true, fails = false } = {}) {
  const asked: CancelRequest[] = [];
  const transport = createRouterTransport(({ service }) => {
    service(CancellationService, {
      readCancellationPage: () => ({ offered, host: "Ada Hosting", language }),
      cancel: (req) => {
        asked.push(req);
        if (fails) throw new ConnectError("write an email to us", Code.ResourceExhausted);
        return { receivedAt: timestampFromMs(0), text: "Vertrag: bakery", emailed };
      },
    });
  });
  return { asked, transport };
}

const type = (label: string, value: string) =>
  fireEvent.change(screen.getByLabelText(label), { target: { value } });

describe("CancelForm", () => {
  it("has the words of the German law, and only what it asks for", async () => {
    const { asked, transport } = server();
    const { container } = renderWithApi(<CancelForm language="de" />, transport);
    // § 312k (2) BGB names these two labels.
    expect(cancelWords.de.title).toBe("Verträge hier kündigen");
    const button = await screen.findByRole("button", { name: "jetzt kündigen" });
    await expectAccessible(container);
    fireEvent.click(button);
    expect(await screen.findByText("Geben Sie Ihren Namen ein.")).toBeVisible();
    expect(screen.getByText("Sagen Sie, welchen Vertrag Sie meinen.")).toBeVisible();
    expect(asked).toHaveLength(0);

    type("Ihr Name", "Anna Example");
    type("Der Vertrag", "bakery");
    type("E-Mail-Adresse für die Bestätigung", "anna@example.com");
    fireEvent.click(button);
    expect(await screen.findByText("Ihre Kündigung ist eingegangen")).toBeVisible();
    expect(screen.getByText("Vertrag: bakery")).toBeVisible();
    expect(screen.getByRole("button", { name: "Als Datei speichern" })).toBeVisible();
    expect(asked[0]).toMatchObject({
      extraordinary: false,
      name: "Anna Example",
      contract: "bakery",
      email: "anna@example.com",
      language: "de",
    });
    expect(asked[0]?.endsOn).toBeUndefined();
  });

  it("takes a cause and a day, and says when it did not work", async () => {
    const { asked, transport } = server({ fails: true });
    renderWithApi(<CancelForm language="en" />, transport);
    fireEvent.click(await screen.findByRole("radio", { name: /Extraordinary/ }));
    fireEvent.click(screen.getByRole("radio", { name: "On a day" }));
    type("Your name", "Anna");
    type("The contract", "bakery");
    type("Email address for the confirmation", "anna@example.com");
    fireEvent.click(screen.getByRole("button", { name: "Cancel now" }));
    expect(await screen.findByText("Choose a day.")).toBeVisible();
    type("Reason", "It was down.");
    type("Day", "2027-03-31");
    fireEvent.click(screen.getByRole("button", { name: "Cancel now" }));
    expect(await screen.findByText(/write an email to us/i)).toBeVisible();
    expect(asked[0]).toMatchObject({
      extraordinary: true,
      reason: "It was down.",
      endsOn: timestampFromMs(Date.UTC(2027, 2, 31)),
    });
  });

  it("asks to save it where no email can be sent", async () => {
    const made = vi.fn(() => "blob:x");
    vi.stubGlobal("URL", Object.assign(URL, { createObjectURL: made, revokeObjectURL: vi.fn() }));
    const { transport } = server({ emailed: false });
    renderWithApi(<CancelForm language="en" />, transport);
    await screen.findByLabelText("Your name");
    type("Your name", "Anna");
    type("The contract", "bakery");
    type("Email address for the confirmation", "anna@example.com");
    fireEvent.click(await screen.findByRole("button", { name: "Cancel now" }));
    expect(
      await screen.findByText("No email can be sent from here. Save this, please."),
    ).toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: "Save as a file" }));
    await waitFor(() => expect(made).toHaveBeenCalledOnce());
  });
});

describe("CancelLink", () => {
  it("is there where something is sold, in the host's language", async () => {
    renderWithApi(<CancelLink />, server().transport);
    const link = await screen.findByRole("link", { name: "Verträge hier kündigen" });
    expect(link).toHaveAttribute("href", "/cancel");
    expect(cancelLanguage(undefined, "fr")).toBe("en");
  });

  it("is not there where nothing is", async () => {
    const { container } = renderWithApi(<CancelLink />, server({ offered: false }).transport);
    await waitFor(() => expect(container).toBeEmptyDOMElement());
  });
});
