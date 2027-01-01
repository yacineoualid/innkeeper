// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  AccountService,
  AuthService,
  GetCurrentUserResponseSchema,
  GetSetupStateResponseSchema,
  SetupService,
} from "@innkeeper/api";
import { fireEvent, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ConfirmAddress } from "./ConfirmAddress.tsx";
import { expectAccessible, fakeAssertion, fakePasskeys, renderWithApi } from "./test-utils.tsx";

const options = JSON.stringify({ challenge: "AQID", rpId: "panel.example.com" });

/** Whose the link is, and who is signed in. */
function server(whose: string, first?: string) {
  let now = first;
  const calls: string[] = [];
  const transport = createRouterTransport(({ service }) => {
    service(AccountService, {
      confirmAddress: () => {
        calls.push(`confirm as ${now}`);
        if (!now) throw new ConnectError("sign in to continue", Code.Unauthenticated);
        if (now !== whose)
          throw new ConnectError("this link is for another account", Code.PermissionDenied);
        return { email: "anna@example.com" };
      },
    });
    service(AuthService, {
      getCurrentUser: () => {
        if (!now) throw new ConnectError("sign in to continue", Code.Unauthenticated);
        return create(GetCurrentUserResponseSchema, {
          user: { id: now, email: `${now}@x.example` },
        });
      },
      beginSignIn: () => ({ ceremonyId: "c1", requestOptionsJson: options }),
      finishSignIn: () => {
        now = whose;
        return {};
      },
    });
    service(SetupService, {
      getSetupState: () => create(GetSetupStateResponseSchema, { needsFirstAdmin: false }),
    });
  });
  return { transport, calls };
}

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("ConfirmAddress", () => {
  it("takes one click of whoever is signed in", async () => {
    const s = server("anna", "anna");
    const { container } = renderWithApi(<ConfirmAddress token="t" language="en" />, s.transport);
    const button = await screen.findByRole("button", { name: "Yes, it is mine" });
    expect(s.calls).toEqual([]);
    await expectAccessible(container);
    fireEvent.click(button);
    expect(await screen.findByText(/^Thank you. anna@example.com is/)).toBeVisible();
    expect(screen.getByRole("link", { name: "Go to your panel" })).toHaveAttribute("href", "/");
  });

  it("asks for the passkey first, in the language of the email", async () => {
    fakePasskeys().get.mockResolvedValue(fakeAssertion());
    const s = server("anna");
    renderWithApi(<ConfirmAddress token="t" language="de" />, s.transport);
    expect(await screen.findByText(/^Melden Sie sich zuerst/)).toBeVisible();
    expect(screen.queryByRole("button", { name: "Ja, das ist meine" })).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Mit Ihrem Passkey anmelden" }));
    expect(await screen.findByText(/^Danke. anna@example.com/)).toBeVisible();
    expect(s.calls).toEqual(["confirm as anna"]);
  });

  it("lets somebody else sign in, whose link it is", async () => {
    fakePasskeys().get.mockResolvedValue(fakeAssertion());
    const s = server("anna", "bert");
    renderWithApi(<ConfirmAddress token="t" language="en" />, s.transport);
    fireEvent.click(await screen.findByRole("button", { name: "Yes, it is mine" }));
    expect(await screen.findByText(/for another account/)).toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: "Sign in with your passkey" }));
    expect(await screen.findByText(/^Thank you. anna@example.com is/)).toBeVisible();
    expect(s.calls).toEqual(["confirm as bert", "confirm as anna"]);
  });

  it("says that it needs a link", async () => {
    renderWithApi(<ConfirmAddress token="" language="en" />, server("anna").transport);
    expect(await screen.findByText(/^This page needs the link/)).toBeVisible();
  });
});
