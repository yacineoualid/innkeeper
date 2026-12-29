// SPDX-License-Identifier: AGPL-3.0-only

import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import { AuthService } from "@innkeeper/api";
import { fireEvent, screen, waitFor } from "@testing-library/react";
import { StrictMode } from "react";
import { describe, expect, it, vi } from "vitest";
import { EnterByLink } from "./EnterByLink.tsx";
import { renderWithApi } from "./test-utils.tsx";

function show(token: string, signedInAs = "", fails = "") {
  const calls: { token: string; instead: boolean }[] = [];
  const entered = vi.fn();
  renderWithApi(
    <StrictMode>
      <EnterByLink token={token} onEntered={entered} />
    </StrictMode>,
    createRouterTransport(({ service }) => {
      service(AuthService, {
        enterByLink: ({ token, instead }) => {
          calls.push({ token, instead });
          if (fails) throw new ConnectError(fails, Code.NotFound);
          if (signedInAs && !instead) return { signedInAs };
          return { user: { id: "u1", name: "John" }, projectId: "p1" };
        },
      });
    }),
  );
  return { calls, entered };
}

describe("a link of a program", () => {
  it("lets somebody in, and asks once", async () => {
    const { calls, entered } = show("abc");
    await waitFor(() => expect(entered).toHaveBeenCalledWith("p1"));
    expect(calls).toEqual([{ token: "abc", instead: false }]);
  });

  it("asks before it signs somebody else out", async () => {
    const { calls, entered } = show("abc", "Olive");
    expect(await screen.findByText("Olive")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Stay as Olive" })).toHaveAttribute("href", "/");
    expect(entered).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole("button", { name: "Go on" }));
    await waitFor(() => expect(entered).toHaveBeenCalledWith("p1"));
    expect(calls.map((c) => c.instead)).toEqual([false, true]);
  });

  it("says what to do when it is over", async () => {
    show("abc", "", "this sign-in link is invalid, expired or already used");
    expect(await screen.findByText("This link does not work any more")).toBeInTheDocument();
    expect(screen.getByText(/invalid, expired or already used/)).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "sign in with it" })).toBeInTheDocument();
  });

  it("does so without a token, too, and asks nobody", async () => {
    const { calls } = show("");
    expect(await screen.findByText("This link does not work any more")).toBeInTheDocument();
    expect(calls).toEqual([]);
  });
});
