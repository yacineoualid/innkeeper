// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { createRouterTransport } from "@connectrpc/connect";
import { AuthService, SignOutResponseSchema, UserSchema } from "@innkeeper/api";
import { fireEvent, screen, waitFor } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { renderWithApi } from "./test-utils.tsx";
import { UserMenu } from "./UserMenu.tsx";

const user = create(UserSchema, { id: "u1", name: "Ada Lovelace", email: "ada@example.com" });

describe("UserMenu", () => {
  it("keeps the sign-out button labelled when only its icon shows", async () => {
    const transport = createRouterTransport(() => {});
    renderWithApi(<UserMenu user={user} />, transport);

    // On phones the text is hidden with CSS, which jsdom does not apply, so
    // check the label that remains rather than the visible text.
    const button = await screen.findByRole("button", { name: "Sign out" });
    expect(button).toHaveAttribute("aria-label", "Sign out");
  });

  it("signs out", async () => {
    const signOut = vi.fn(() => create(SignOutResponseSchema, {}));
    const transport = createRouterTransport(({ service }) => {
      service(AuthService, { signOut });
    });
    renderWithApi(<UserMenu user={user} />, transport);

    fireEvent.click(await screen.findByRole("button", { name: "Sign out" }));
    await waitFor(() => expect(signOut).toHaveBeenCalledOnce());
  });
});
