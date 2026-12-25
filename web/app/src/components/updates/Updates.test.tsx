// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromMs } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  ChangeKind,
  GetUpdatesResponseSchema,
  type SetDailyLookRequest,
  UpdateService,
  UpdatesSchema,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { StepUpProvider } from "../StepUp.tsx";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { UpdateNotice, Updates } from "./Updates.tsx";

const lookedAt = timestampFromMs(Date.UTC(2026, 11, 25, 10));
const newer = {
  version: "0.1.2",
  date: "2026-12-21",
  url: "https://github.com/yacineoualid/innkeeper/releases/tag/v0.1.2",
  changes: [
    { kind: ChangeKind.BREAKING, text: "Another way" },
    { kind: ChangeKind.FEATURE, text: "A page for updates" },
    { kind: ChangeKind.FIX, text: "A fault" },
    { kind: ChangeKind.FIX, text: "A fault" },
  ],
  mends: ["Strangers could read it"],
  from: "0.1.0",
};

function transportFor(
  updates: MessageInitShape<typeof UpdatesSchema>,
  { refuse = "", setDailyLook = vi.fn((_: SetDailyLookRequest) => ({})) } = {},
) {
  let state = create(UpdatesSchema, updates);
  const lookForUpdates = vi.fn(() => {
    if (refuse) throw new ConnectError(refuse, Code.Internal);
    state = create(UpdatesSchema, { version: "0.1.0", daily: true, lookedAt, newer });
    return {};
  });
  const transport = createRouterTransport(({ service }) => {
    service(UpdateService, {
      getUpdates: () => create(GetUpdatesResponseSchema, { updates: state }),
      lookForUpdates,
      setDailyLook,
    });
  });
  return { transport, lookForUpdates, setDailyLook };
}

/** The page of somebody who manages servers. */
const Page = () => (
  <StepUpProvider>
    <Updates canManage />
  </StepUpProvider>
);

const Reader = () => (
  <StepUpProvider>
    <Updates canManage={false} />
  </StepUpProvider>
);

describe("Updates", () => {
  it("shows what a newer version mends and changes, and how to install it", async () => {
    const { transport } = transportFor({ version: "0.1.0", daily: true, lookedAt, newer });
    const { container } = renderWithApi(<Reader />, transport);
    expect(await screen.findByRole("heading", { name: "Innkeeper 0.1.0" })).toBeVisible();
    expect(screen.getByText("0.1.2 available")).toBeVisible();
    expect(screen.getByText("It fixes a security problem that your version has")).toBeVisible();
    expect(screen.getByText("Strangers could read it")).toBeVisible();
    expect(screen.getByText(/^Released on .*2026/)).toBeVisible();
    const mended = within(screen.getByRole("region", { name: "Fixed" }));
    expect(mended.getAllByRole("listitem")).toHaveLength(1);
    expect(screen.getByRole("region", { name: "Works differently" })).toBeVisible();
    expect(screen.getByLabelText("Command to load the installer")).toHaveValue(
      "curl -fsSLO https://github.com/yacineoualid/innkeeper/releases/download/v0.1.2/install.sh",
    );
    expect(screen.getByLabelText("Command to run it")).toHaveValue(
      "sudo bash install.sh --version v0.1.2",
    );
    // Whoever may only look changes nothing.
    expect(screen.queryByRole("button", { name: "Look now" })).toBeNull();
    expect(screen.queryByRole("switch")).toBeNull();
    await expectAccessible(container);
  });

  it("says which version comes first for one that is too old", async () => {
    const { transport } = transportFor({
      version: "0.1.0",
      lookedAt,
      newer: { ...newer, mends: [], tooFar: true, version: "0.3.0", from: "0.2.0" },
    });
    renderWithApi(<Reader />, transport);
    expect(await screen.findByText("Install 0.2.0 first")).toBeVisible();
    expect(screen.getByLabelText("Command to run it")).toHaveValue(
      "sudo bash install.sh --version v0.2.0",
    );
    expect(screen.queryByText(/security problem/)).toBeNull();
  });

  it("looks now, and shows what it found", async () => {
    const { transport, lookForUpdates } = transportFor({ version: "0.1.0", daily: true });
    renderWithApi(<Page />, transport);
    expect(await screen.findByText(/has not looked for a newer version yet/)).toBeVisible();
    expect(screen.queryByText("Newest version")).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Look now" }));
    expect(await screen.findByText("0.1.2 available")).toBeVisible();
    expect(lookForUpdates).toHaveBeenCalledTimes(1);
  });

  it("says why there was no answer, and why a look failed", async () => {
    const { transport } = transportFor(
      { version: "0.1.0", daily: true, lookedAt, problem: "GitHub answered 500" },
      { refuse: "internal error" },
    );
    const { container } = renderWithApi(<Page />, transport);
    expect(await screen.findByText(/^GitHub answered 500\. Innkeeper asks again/)).toBeVisible();
    expect(screen.getByText("Newest version")).toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: "Look now" }));
    expect(await screen.findByText(/internal error/i)).toBeVisible();
    await expectAccessible(container);
  });

  it("turns the daily look off", async () => {
    const { transport, setDailyLook } = transportFor({ version: "0.1.0", daily: true, lookedAt });
    renderWithApi(<Page />, transport);
    fireEvent.click(await screen.findByRole("switch", { name: "Look for updates once a day" }));
    await waitFor(() => expect(setDailyLook).toHaveBeenCalledTimes(1));
    expect(setDailyLook.mock.calls[0]?.[0].daily).toBe(false);
  });
});

describe("UpdateNotice", () => {
  it("tells of a newer version, and of nothing else", async () => {
    const { transport } = transportFor({ version: "0.1.0", lookedAt, newer });
    const { container, unmount } = renderWithApi(<UpdateNotice />, transport);
    expect(await screen.findByText("Innkeeper 0.1.2 is available")).toBeVisible();
    expect(screen.getByText(/It fixes a security problem that your version has/)).toBeVisible();
    expect(screen.getByRole("link")).toHaveAttribute("href", "/console/updates");
    await expectAccessible(container);
    unmount();

    const none = transportFor({ version: "0.1.2", lookedAt });
    const view = renderWithApi(<UpdateNotice />, none.transport);
    await waitFor(() => expect(view.container.textContent).toBe(""));
  });
});
