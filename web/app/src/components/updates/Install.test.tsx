// SPDX-License-Identifier: AGPL-3.0-only

import { clone, create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromMs } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  GetUpdatesResponseSchema,
  type InstallUpdateRequest,
  UpdateResult,
  UpdateRunSchema,
  UpdateService,
  UpdateStep,
  UpdatesSchema,
} from "@innkeeper/api";
import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { forgetVersion, noteAnswer } from "../../lib/version.ts";
import { StepUpProvider } from "../StepUp.tsx";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { Updates } from "./Updates.tsx";

type Init = MessageInitShape<typeof UpdatesSchema>;

const at = timestampFromMs(Date.UTC(2026, 11, 25, 10));
const main = { nodeId: "1", name: "main", version: "0.2.0", main: true };
const web = { nodeId: "2", name: "web1", version: "0.2.0" };
const newer = { version: "0.3.0", from: "0.2.0", url: "https://example.com/v0.3.0" };
const before: Init = { version: "0.2.0", daily: true, lookedAt: at, newer, servers: [main] };

/** The page, with an API whose state can be changed, or that is away. */
function show(updates: Init, { canManage = true, refuse = "" } = {}) {
  const api = { state: create(UpdatesSchema, updates), away: false };
  const installUpdate = vi.fn((_: InstallUpdateRequest) => {
    if (refuse) throw new ConnectError(refuse, Code.FailedPrecondition);
    api.state.run = create(UpdateRunSchema, {
      version: "0.3.0",
      startedBy: "Ada",
      startedAt: at,
      servers: [{ nodeId: "1", name: "main", step: UpdateStep.LOAD }],
    });
    return {};
  });
  const transport = createRouterTransport(({ service }) => {
    service(UpdateService, {
      getUpdates: () => {
        if (api.away) throw new ConnectError("gone", Code.Unavailable);
        return create(GetUpdatesResponseSchema, { updates: clone(UpdatesSchema, api.state) });
      },
      installUpdate,
    });
  });
  const view = renderWithApi(
    <StepUpProvider>
      <Updates canManage={canManage} />
    </StepUpProvider>,
    transport,
  );
  return { api, installUpdate, ...view };
}

const steps = () =>
  within(screen.getByRole("list", { name: "Steps" }))
    .getAllByRole("listitem")
    .map((li) => li.textContent);

describe("Installing an update", () => {
  afterEach(() => {
    forgetVersion();
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  });

  it("says what happens, starts it, and follows it through a restart", async () => {
    const { api, installUpdate, container } = show({ ...before, backsUp: true });
    fireEvent.click(await screen.findByRole("button", { name: "Install 0.3.0…" }));
    const dialog = within(await screen.findByRole("dialog", { name: "Install Innkeeper 0.3.0" }));
    expect(dialog.getByText(/0\.2\.0 comes back by itself/)).toBeVisible();
    expect(dialog.queryByText(/one by one/)).toBeNull();
    await expectAccessible(document.body);
    fireEvent.click(dialog.getByRole("button", { name: "Install it now" }));
    expect(
      await screen.findByRole("heading", { name: "Innkeeper 0.3.0 is being installed" }),
    ).toBeVisible();
    expect(installUpdate).toHaveBeenCalledTimes(1);
    expect(installUpdate.mock.calls[0]?.[0]).toMatchObject({
      version: "0.3.0",
      withoutBackup: false,
    });
    expect(steps()).toEqual([
      "Look whether it can be done: Done",
      "Load it, and check who made it: Under way",
      "Install it. The panel is away for some seconds: Not yet",
      "Look whether all is well: Not yet",
    ]);
    // There is no second one while it goes on.
    expect(screen.queryByRole("button", { name: "Install 0.3.0…" })).toBeNull();
    await expectAccessible(container);

    // The panel is away, and the page stays.
    api.away = true;
    expect(await screen.findByText(/The panel starts again/, {}, { timeout: 4_000 })).toBeVisible();
    expect(steps()).toHaveLength(4);
    api.away = false;
    await waitFor(() => expect(screen.queryByText(/The panel starts again/)).toBeNull(), {
      timeout: 4_000,
    });
  });

  it("goes on without a backup, if somebody says so", async () => {
    const { installUpdate } = show({ ...before, backsUp: true, servers: [main, web] });
    fireEvent.click(await screen.findByRole("button", { name: "Install 0.3.0…" }));
    expect(await screen.findByText(/then the others one by one/)).toBeVisible();
    fireEvent.click(screen.getByRole("checkbox", { name: /Do not back up/ }));
    fireEvent.click(screen.getByRole("button", { name: "Install it now" }));
    await waitFor(() => expect(installUpdate).toHaveBeenCalledTimes(1));
    expect(installUpdate.mock.calls[0]?.[0].withoutBackup).toBe(true);
  });

  it("says why it does not start", async () => {
    show(before, { refuse: "an update goes on already" });
    fireEvent.click(await screen.findByRole("button", { name: "Install 0.3.0…" }));
    expect(screen.queryByRole("checkbox")).toBeNull(); // there is no place for backups
    fireEvent.click(await screen.findByRole("button", { name: "Install it now" }));
    expect(await screen.findByText("An update goes on already.")).toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("offers it only where it can be done, and to who may", async () => {
    const { unmount } = show(before, { canManage: false });
    fireEvent.click(await screen.findByRole("button", { name: "Show the commands for it" }));
    expect(await screen.findByLabelText("Command to run it")).toBeVisible();
    expect(screen.queryByRole("button", { name: /^Install/ })).toBeNull();
    unmount();
    show({ ...before, impossible: "No server has the control plane's role." });
    expect(await screen.findByText("No server has the control plane's role.")).toBeVisible();
    expect(screen.queryByRole("button", { name: /^Install/ })).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Show the commands for it" }));
    expect(await screen.findByLabelText("Command to run it")).toBeVisible();
  });

  it("says why it went back, and how the other servers are", async () => {
    const run = { version: "0.3.0", startedBy: "Ada", startedAt: at, endedAt: at };
    const { container, unmount } = show({
      ...before,
      run: {
        ...run,
        result: UpdateResult.WENT_BACK,
        problem: "innkeeper-core did not start.",
        servers: [
          { nodeId: "1", name: "main", step: UpdateStep.BACK, result: UpdateResult.WENT_BACK },
          { nodeId: "2", name: "web1" },
        ],
      },
    });
    expect(
      await screen.findByText("It did not work, and the version before runs again"),
    ).toBeVisible();
    expect(screen.getByText("innkeeper-core did not start.")).toBeVisible();
    expect(steps().slice(2)).toEqual(["Install it: Failed", "Go back to 0.2.0: Done"]);
    expect(
      within(screen.getByRole("list", { name: "Other servers" })).getByText("Not updated"),
    ).toBeVisible();
    // It can be tried again.
    expect(screen.getByRole("button", { name: "Install 0.3.0…" })).toBeEnabled();
    await expectAccessible(container);
    unmount();

    show({
      ...before,
      version: "0.3.0",
      newer: undefined,
      servers: [
        { ...main, version: "0.3.0" },
        { ...web, behind: true },
      ],
      run: {
        ...run,
        result: UpdateResult.INSTALLED,
        problem: "Not on web1: see below.",
        servers: [
          { nodeId: "1", name: "main", step: UpdateStep.CHECK, result: UpdateResult.INSTALLED },
          { nodeId: "2", name: "web1", result: UpdateResult.REFUSED, problem: "No room." },
        ],
      },
    });
    expect(await screen.findByText("No room.")).toBeVisible();
    expect(screen.queryByRole("list", { name: "Steps" })).toBeNull();
    expect(screen.getByText("web1 runs an older version")).toBeVisible();
  });

  it("brings the servers that are behind to the version that runs", async () => {
    const { installUpdate } = show({
      ...before,
      newer: undefined,
      servers: [main, { ...web, version: "0.1.0", behind: true }],
    });
    fireEvent.click(await screen.findByRole("button", { name: "Bring to 0.2.0" }));
    await waitFor(() => expect(installUpdate).toHaveBeenCalledTimes(1));
    expect(installUpdate.mock.calls[0]?.[0].version).toBe("0.2.0");
  });

  it("loads itself anew once another version answers", async () => {
    const reload = vi.fn();
    vi.stubGlobal("location", { ...window.location, reload });
    show(before);
    expect(await screen.findByRole("button", { name: "Install 0.3.0…" })).toBeVisible();
    act(() => noteAnswer("0.2.0"));
    expect(reload).not.toHaveBeenCalled();
    act(() => noteAnswer("0.3.0"));
    await waitFor(() => expect(reload).toHaveBeenCalledTimes(1));
  });

  it("waits with that until the update is over", async () => {
    const reload = vi.fn();
    vi.stubGlobal("location", { ...window.location, reload });
    const { api } = show(before);
    expect(await screen.findByRole("button", { name: "Install 0.3.0…" })).toBeVisible();
    act(() => noteAnswer("0.2.0"));
    // Somebody else started it, and the new control plane answers already.
    api.state.run = create(UpdateRunSchema, {
      version: "0.3.0",
      startedAt: at,
      servers: [{ nodeId: "1", name: "main", step: UpdateStep.INSTALL }],
    });
    act(() => noteAnswer("0.3.0"));
    expect(
      await screen.findByRole("heading", { name: "Innkeeper 0.3.0 is being installed" }),
    ).toBeVisible();
    // The edge starts again.
    api.away = true;
    expect(await screen.findByText(/The panel starts again/, {}, { timeout: 4_000 })).toBeVisible();
    expect(reload).not.toHaveBeenCalled();
    api.away = false;
    Object.assign(api.state.run, { endedAt: at, result: UpdateResult.INSTALLED });
    await waitFor(() => expect(reload).toHaveBeenCalledTimes(1), { timeout: 4_000 });
  });
});
