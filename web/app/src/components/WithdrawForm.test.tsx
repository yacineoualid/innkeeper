// SPDX-License-Identifier: AGPL-3.0-only

import { timestampFromMs } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import { WithdrawalService, type WithdrawRequest } from "@innkeeper/api";
import { fireEvent, screen, waitFor } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { frontWords } from "../lib/frontWords.ts";
import { withdrawWords } from "../lib/withdrawWords.ts";
import { expectAccessible, renderWithApi } from "./test-utils.tsx";
import { WithdrawForm } from "./WithdrawForm.tsx";
import { WithdrawLink } from "./WithdrawLink.tsx";

function server({ offered = true, emailed = true, fails = false } = {}) {
  const asked: WithdrawRequest[] = [];
  const transport = createRouterTransport(({ service }) => {
    service(WithdrawalService, {
      readWithdrawalPage: () => ({ offered, host: "Ada Hosting", language: "de" }),
      withdraw: (req) => {
        asked.push(req);
        if (fails) throw new ConnectError("write an email to us", Code.ResourceExhausted);
        return { receivedAt: timestampFromMs(0), text: "Vertrag: 2345-6789", emailed };
      },
    });
  });
  return { asked, transport };
}

const type = (label: string, value: string) =>
  fireEvent.change(screen.getByLabelText(label), { target: { value } });

describe("WithdrawForm", () => {
  it("has the words of the law, and only what it asks for", async () => {
    // § 356a BGB, and article 11a of Directive 2011/83/EU.
    expect(withdrawWords.de.title).toBe("Vertrag widerrufen");
    expect(withdrawWords.de.button).toBe("Widerruf bestätigen");
    expect(withdrawWords.en.title).toBe("Withdraw from contract here");
    expect(withdrawWords.en.button).toBe("Confirm withdrawal");
    expect(frontWords.de.withdraw).toBe(withdrawWords.de.title);
    expect(frontWords.en.withdraw).toBe(withdrawWords.en.title);

    const { asked, transport } = server();
    const { container } = renderWithApi(
      <WithdrawForm language="de" contract="2345-6789" />,
      transport,
    );
    const button = await screen.findByRole("button", { name: "Widerruf bestätigen" });
    expect(screen.getAllByRole("textbox")).toHaveLength(3);
    await expectAccessible(container);
    fireEvent.click(button);
    expect(await screen.findByText("Geben Sie Ihren Namen ein.")).toBeVisible();
    expect(asked).toHaveLength(0);
    // The number of the order came with the link.
    expect(screen.getByLabelText("Der Vertrag")).toHaveValue("2345-6789");
    type("Ihr Name", "Anna Müller");
    type("E-Mail-Adresse für die Eingangsbestätigung", "anna@example.com");
    fireEvent.click(button);
    expect(await screen.findByText("Ihr Widerruf ist eingegangen")).toBeVisible();
    expect(screen.getByText("Eine Eingangsbestätigung geht an anna@example.com.")).toBeVisible();
    expect(screen.getByText("Vertrag: 2345-6789")).toBeVisible();
    expect(asked[0]).toMatchObject({
      name: "Anna Müller",
      contract: "2345-6789",
      email: "anna@example.com",
      language: "de",
    });
  });

  it("says when it did not work, and asks to save it where no email can be sent", async () => {
    const failing = server({ fails: true });
    const { unmount } = renderWithApi(<WithdrawForm language="en" />, failing.transport);
    const fill = async () => {
      fireEvent.change(await screen.findByLabelText("Your name"), { target: { value: "Anna" } });
      type("The contract", "bakery");
      type("Email address for the receipt", "anna@example.com");
      fireEvent.click(screen.getByRole("button", { name: "Confirm withdrawal" }));
    };
    await fill();
    expect(await screen.findByText(/write an email to us/i)).toBeVisible();
    unmount();

    const made = vi.fn(() => "blob:x");
    vi.stubGlobal("URL", Object.assign(URL, { createObjectURL: made, revokeObjectURL: vi.fn() }));
    renderWithApi(<WithdrawForm language="en" />, server({ emailed: false }).transport);
    await fill();
    expect(await screen.findByText(/No email can be sent from here/)).toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: "Save as a file" }));
    await waitFor(() => expect(made).toHaveBeenCalledOnce());
  });
});

describe("WithdrawLink", () => {
  it("is there where consumers can withdraw, in the host's language", async () => {
    renderWithApi(<WithdrawLink />, server().transport);
    const link = await screen.findByRole("link", { name: "Vertrag widerrufen" });
    expect(link).toHaveAttribute("href", "/withdraw");
  });

  it("is not there where nobody can", async () => {
    const { container } = renderWithApi(<WithdrawLink />, server({ offered: false }).transport);
    await waitFor(() => expect(container).toBeEmptyDOMElement());
  });
});
