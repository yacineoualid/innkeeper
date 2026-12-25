// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromMs } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  GetGuardResponseSchema,
  GuardService,
  GuardSettingsSchema,
  type LiftBanRequest,
  NeverBannedSchema,
  type SetGuardRequest,
  type SetSiteSignInsRequest,
  SignInService,
  SparedReason,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { StepUpProvider } from "../StepUp.tsx";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { Guard } from "./Guard.tsx";
import { SiteSignIns } from "./SiteSignIns.tsx";

const at = timestampFromMs(Date.UTC(2026, 11, 24, 10));
const ban = {
  id: "b1",
  address: "192.0.2.7",
  service: SignInService.SSH,
  server: "web-1",
  failures: 5,
  beganAt: at,
  endsAt: timestampFromMs(Date.UTC(2026, 11, 24, 10, 15)),
};
const office = create(NeverBannedSchema, { address: "198.51.100.0/24", note: "The office" });

function setup(
  answer: MessageInitShape<typeof GetGuardResponseSchema>,
  { canManage = true, refuse = "" } = {},
) {
  const setGuard = vi.fn((_: SetGuardRequest) => {
    if (refuse) throw new ConnectError(refuse, Code.InvalidArgument);
    return {};
  });
  const liftBan = vi.fn((_: LiftBanRequest) => ({}));
  const transport = createRouterTransport(({ service }) => {
    service(GuardService, {
      getGuard: () =>
        create(GetGuardResponseSchema, {
          ...answer,
          settings: create(GuardSettingsSchema, { on: true, never: [office] }),
        }),
      setGuard,
      liftBan,
    });
  });
  const view = renderWithApi(
    <StepUpProvider>
      <Guard canManage={canManage} />
    </StepUpProvider>,
    transport,
  );
  return { ...view, setGuard, liftBan };
}

describe("Guard", () => {
  it("shows who is banned, and lifts a ban", async () => {
    const { container, liftBan } = setup({
      bans: [ban],
      banned: 1,
      ended: [{ ...ban, id: "b0", address: "2001:db8:1:2::/64", liftedAt: at }],
      lastDay: [
        { service: SignInService.SSH, count: 1234n },
        { service: SignInService.PANEL, count: 0n },
      ],
      spared: [
        {
          address: "198.51.100.9",
          service: SignInService.PANEL,
          failures: 20,
          at,
          reason: SparedReason.LISTED,
        },
      ],
      problems: [{ nodeId: "n2", server: "web-2", message: "nftables is not installed" }],
    });
    const table = await screen.findByRole("table", { name: "Banned addresses" });
    expect(within(table).getAllByRole("row")[1]).toHaveTextContent(
      /^192\.0\.2\.7SSH on web-15 times.*Lift$/,
    );
    expect(screen.getByText("1 banned")).toBeVisible();
    expect(
      screen.getByText("Failed sign-ins in the last 24 hours: SSH 1,234.", { exact: true }),
    ).toBeVisible();
    expect(screen.getByRole("table", { name: "Bans that are over" })).toHaveTextContent(
      /2001:db8:1:2::\/64.*lifted/,
    );
    expect(screen.getByRole("list", { name: "Failed often, but not banned" })).toHaveTextContent(
      /198\.51\.100\.9: The panel, 20 times.*It is on your list\./,
    );
    expect(screen.getByRole("alert")).toHaveTextContent(
      "Bans do not work on web-2: nftables is not installed.",
    );
    await expectAccessible(container);
    fireEvent.click(screen.getByRole("button", { name: "Lift the ban of 192.0.2.7" }));
    await waitFor(() => expect(liftBan).toHaveBeenCalled());
    expect(liftBan.mock.calls[0]?.[0].id).toBe("b1");
  });

  it("says which servers take passwords over SSH", async () => {
    const { container } = setup({ passwordServers: ["web-1", "web-2"] });
    expect(await screen.findByText("web-1, web-2: SSH takes passwords")).toBeVisible();
    await expectAccessible(container);
  });

  it("changes who is never banned", async () => {
    const { setGuard } = setup({});
    expect(await screen.findByText("Nobody is banned now.")).toBeVisible();
    const form = screen.getByRole("form", { name: "Never ban an address" });
    fireEvent.change(within(form).getByLabelText("Address or network"), {
      target: { value: " 203.0.113.5 " },
    });
    fireEvent.change(within(form).getByLabelText("Whose it is"), { target: { value: "Ada" } });
    fireEvent.submit(form);
    await waitFor(() => expect(setGuard).toHaveBeenCalledTimes(1));
    expect(setGuard.mock.calls[0]?.[0].settings).toMatchObject({
      on: true,
      never: [office, { address: "203.0.113.5", note: "Ada" }],
    });
    await waitFor(() => expect(within(form).getByLabelText("Whose it is")).toHaveValue(""));
    fireEvent.click(screen.getByRole("button", { name: `Remove ${office.address} from the list` }));
    await waitFor(() => expect(setGuard).toHaveBeenCalledTimes(2));
    expect(setGuard.mock.calls[1]?.[0].settings?.never).toEqual([]);
    const off = screen.getByRole("switch", { name: "Ban addresses that fail to sign in" });
    await waitFor(() => expect(off).toBeEnabled());
    fireEvent.click(off);
    await waitFor(() => expect(setGuard).toHaveBeenCalledTimes(3));
    expect(setGuard.mock.calls[2]?.[0].settings).toMatchObject({ on: false, never: [office] });
  });

  it("says what is wrong with an address, and keeps it to correct", async () => {
    setup({}, { refuse: '"office" is not an address' });
    const form = await screen.findByRole("form", { name: "Never ban an address" });
    const address = within(form).getByLabelText("Address or network");
    fireEvent.change(address, { target: { value: "office" } });
    fireEvent.submit(form);
    expect(await screen.findByText('"office" is not an address.')).toBeVisible();
    expect(address).toHaveValue("office");
  });

  it("changes nothing for those who may only look", async () => {
    const { container } = setup({ bans: [ban], banned: 1 }, { canManage: false });
    expect(await screen.findByRole("table", { name: "Banned addresses" })).toBeVisible();
    expect(screen.queryByRole("button")).toBeNull();
    expect(screen.queryByRole("switch")).toBeNull();
    await expectAccessible(container);
  });
});

describe("SiteSignIns", () => {
  function site(limited: boolean, applies: boolean, canManage = true) {
    const setSiteSignIns = vi.fn((_: SetSiteSignInsRequest) => ({}));
    const transport = createRouterTransport(({ service }) => {
      service(GuardService, { getSiteSignIns: () => ({ limited, applies }), setSiteSignIns });
    });
    return {
      ...renderWithApi(<SiteSignIns siteId="s1" canManage={canManage} />, transport),
      setSiteSignIns,
    };
  }

  it("turns the limit off", async () => {
    const { container, setSiteSignIns } = site(true, true);
    const limit = await screen.findByRole("switch", {
      name: "Slow down failed sign-ins to WordPress",
    });
    expect(limit).toBeChecked();
    await expectAccessible(container);
    fireEvent.click(limit);
    await waitFor(() => expect(setSiteSignIns).toHaveBeenCalled());
    expect(setSiteSignIns.mock.calls[0]?.[0]).toMatchObject({ siteId: "s1", limited: false });
  });

  it("only says how it is to those who may only look", async () => {
    site(false, true, false);
    expect(
      await screen.findByText("Slow down failed sign-ins to WordPress: off", { exact: true }),
    ).toBeVisible();
    expect(screen.queryByRole("switch")).toBeNull();
  });

  it("is not there for a site that has only files", async () => {
    const { container } = site(true, false);
    await new Promise((r) => setTimeout(r, 50));
    expect(container).toBeEmptyDOMElement();
  });
});
