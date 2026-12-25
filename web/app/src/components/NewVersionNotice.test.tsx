// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { createTransport, UpdateService } from "@innkeeper/api";
import { act, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { forgetVersion, noteAnswer, noteVersion } from "../lib/version.ts";
import { NewVersionNotice } from "./NewVersionNotice.tsx";
import { expectAccessible } from "./test-utils.tsx";

describe("NewVersionNotice", () => {
  afterEach(() => {
    forgetVersion();
    vi.unstubAllGlobals();
  });

  it("says once another version answers than the one of this page", async () => {
    let version = "0.2.0";
    vi.stubGlobal(
      "fetch",
      vi.fn(
        async () =>
          new Response("{}", {
            headers: { "content-type": "application/json", "innkeeper-version": version },
          }),
      ),
    );
    const client = createClient(
      UpdateService,
      createTransport("http://panel.test/rpc", [noteVersion]),
    );
    const { container } = render(<NewVersionNotice />);
    await act(() => client.getUpdates({}));
    await act(() => client.getUpdates({}));
    act(() => noteAnswer(null)); // before somebody signed in, nothing is told
    expect(container).toBeEmptyDOMElement();
    version = "0.3.0";
    await act(() => client.getUpdates({}));
    expect(screen.getByText("Innkeeper was updated")).toBeVisible();
    expect(screen.getByRole("button", { name: "Load this page again" })).toBeVisible();
    await expectAccessible(container);
  });
});
