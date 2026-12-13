// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { createRouterTransport } from "@connectrpc/connect";
import { AuthService, SignOutResponseSchema, UserSchema } from "@innkeeper/api";
import { fireEvent, screen, waitFor } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { renderWithApi } from "./test-utils.tsx";
import { UserMenu } from "./UserMenu.tsx";

const user = create(UserSchema, { name: "Amira Benali", email: "amira@example.com" });

function server(signOut = vi.fn()) {
  return createRouterTransport(({ service }) => {
    service(AuthService, {
      signOut: () => {
        signOut();
        return create(SignOutResponseSchema, {});
      },
    });
  });
}

describe("UserMenu", () => {
  // On small screens both controls show only an icon. Their text must stay in
  // the accessible name, so screen readers announce the same at every width.
  it("names the account link and the sign-out button", async () => {
    renderWithApi(<UserMenu user={user} />, server());

    const account = await screen.findByRole("link", {
      name: "Amira Benali amira@example.com",
    });
    expect(account).toHaveAttribute("href", "/console/account");
    expect(screen.getByRole("button", { name: "Sign out" })).toBeEnabled();
  });

  it("signs out", async () => {
    const signOut = vi.fn();
    renderWithApi(<UserMenu user={user} />, server(signOut));

    fireEvent.click(await screen.findByRole("button", { name: "Sign out" }));
    await waitFor(() => expect(signOut).toHaveBeenCalledOnce());
  });
});
