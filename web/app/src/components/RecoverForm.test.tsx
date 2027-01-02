// SPDX-License-Identifier: AGPL-3.0-only

import { createRouterTransport } from "@connectrpc/connect";
import { RecoveryService } from "@innkeeper/api";
import { fireEvent, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { RecoverForm } from "./RecoverForm.tsx";
import { expectAccessible, renderWithApi } from "./test-utils.tsx";

const server = (emails: boolean, asked: string[] = []) =>
  createRouterTransport(({ service }) => {
    service(RecoveryService, {
      getRecoveryOptions: () => ({ emails }),
      requestRecovery: (req) => {
        asked.push(req.email);
        return {};
      },
    });
  });

describe("RecoverForm without a link", () => {
  it("has one sent, and says the same whoever asks", async () => {
    const asked: string[] = [];
    renderWithApi(<RecoverForm token="" onRecovered={vi.fn()} />, server(true, asked));
    fireEvent.change(await screen.findByLabelText("Email address"), {
      target: { value: "anna@example.com" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Send me a link" }));
    expect(await screen.findByRole("heading", { name: "Look into your mail" })).toBeVisible();
    expect(screen.getByRole("status")).toHaveTextContent(
      "If anna@example.com has an account here, a link is on its way.",
    );
    expect(asked).toEqual(["anna@example.com"]);
    fireEvent.click(screen.getByRole("button", { name: "Send it again" }));
    await vi.waitFor(() => expect(asked).toHaveLength(2));
    await expectAccessible();
    fireEvent.click(screen.getByRole("button", { name: "Another address" }));
    expect(screen.getByLabelText("Email address")).toHaveValue("");
  });

  it("says whom to ask where no emails can be sent", async () => {
    renderWithApi(<RecoverForm token="" onRecovered={vi.fn()} />, server(false));
    expect(
      await screen.findByText(/^No emails are sent from here\. Ask whoever runs the server/),
    ).toBeInTheDocument();
    expect(screen.queryByLabelText("Email address")).not.toBeInTheDocument();
    expect(screen.getByText(/innkeeper-core recovery-url/)).toBeInTheDocument();
  });
});
