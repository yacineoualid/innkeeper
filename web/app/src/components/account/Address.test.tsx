// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import { AccountService, AuthService, GetCurrentUserResponseSchema } from "@innkeeper/api";
import { fireEvent, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { StepUpProvider } from "../StepUp.tsx";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { AddressCard, AddressNotice } from "./Address.tsx";

function server(emailConfirmed: boolean, emailHere = false) {
  const calls: string[] = [];
  const transport = createRouterTransport(({ service }) => {
    service(AuthService, {
      getCurrentUser: () =>
        create(GetCurrentUserResponseSchema, {
          user: { id: "u1", email: "anna@exmaple.com", name: "Anna" },
          emailConfirmed,
          emailHere,
        }),
    });
    service(AccountService, {
      sendAddressLink: () => {
        calls.push("again");
        return {};
      },
      changeAddress: (req) => {
        if (req.email === "full@example.com")
          throw new ConnectError("you have had several of these", Code.ResourceExhausted);
        calls.push(req.email);
        return {};
      },
    });
  });
  return { transport, calls };
}

describe("an address that nobody has confirmed", () => {
  const notice = (s: ReturnType<typeof server>) =>
    renderWithApi(
      <StepUpProvider>
        <AddressNotice email="anna@exmaple.com" />
      </StepUpProvider>,
      s.transport,
    );

  it("can have the email once more", async () => {
    const s = server(false);
    const { container } = notice(s);
    expect(await screen.findByText("Is anna@exmaple.com your address?")).toBeVisible();
    await expectAccessible(container);
    fireEvent.click(screen.getByRole("button", { name: "Send the email again" }));
    expect(await screen.findByText(/on its way to anna@exmaple.com. Only the link/)).toBeVisible();
    expect(s.calls).toEqual(["again"]);
  });

  it("can be corrected", async () => {
    const s = server(false);
    notice(s);
    fireEvent.click(await screen.findByRole("button", { name: "It is another one" }));
    const field = screen.getByLabelText("Your address");
    fireEvent.change(field, { target: { value: "full@example.com" } });
    fireEvent.click(screen.getByRole("button", { name: "Send a link there" }));
    expect(await screen.findByText(/several of these/)).toBeVisible();
    fireEvent.change(field, { target: { value: "anna@example.com" } });
    fireEvent.click(screen.getByRole("button", { name: "Send a link there" }));
    expect(await screen.findByText(/It is your address once you open the link/)).toBeVisible();
    expect(screen.queryByLabelText("Your address")).toBeNull();
    expect(s.calls).toEqual(["anna@example.com"]);
  });
});

describe("one's address", () => {
  const card = (confirmed: boolean, here = false) =>
    renderWithApi(
      <StepUpProvider>
        <AddressCard />
      </StepUpProvider>,
      server(confirmed, here).transport,
    );

  it("says that it is one's own, and can be another one", async () => {
    const { container } = card(true);
    expect(await screen.findByText("Yours")).toBeVisible();
    expect(screen.queryByRole("button", { name: "Send the email again" })).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Use another address" }));
    expect(screen.getByLabelText("Your address")).toBeVisible();
    await expectAccessible(container);
    fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
    expect(screen.queryByLabelText("Your address")).toBeNull();
  });

  it("says that one elsewhere would be safer, if its mail is here", async () => {
    const elsewhere = card(true);
    await screen.findByText(/^It lets you back in if you lose your passkeys/);
    expect(screen.queryByText(/An address elsewhere would be safer/)).toBeNull();
    elsewhere.unmount();
    card(true, true);
    expect(await screen.findByText(/An address elsewhere would be safer/)).toBeVisible();
  });

  it("says that nobody has confirmed it", async () => {
    card(false);
    expect(await screen.findByText("Not confirmed")).toBeVisible();
    expect(screen.getByRole("button", { name: "Send the email again" })).toBeVisible();
  });
});
