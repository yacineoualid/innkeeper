// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromMs } from "@bufbuild/protobuf/wkt";
import { createRouterTransport } from "@connectrpc/connect";
import {
  FirewallRuleSchema,
  FirewallService,
  FirewallState,
  GetFirewallResponseSchema,
  type KeepFirewallRequest,
  ListListenersResponseSchema,
  Protocol,
  RulePurpose,
  type SetFirewallRequest,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { openingCommands, portsOf, readDraft, timeLeft } from "../../lib/firewall.ts";
import { StepUpProvider } from "../StepUp.tsx";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { WhoGetsIn } from "./Firewall.tsx";

const rules = [
  { port: 22, protocol: Protocol.TCP, purpose: RulePurpose.SSH },
  { port: 443, protocol: Protocol.TCP, purpose: RulePurpose.SITES },
];
const db = { port: 5432, protocol: Protocol.TCP, from: ["192.0.2.0/24"], note: "The office" };

function setup(
  answer: MessageInitShape<typeof GetFirewallResponseSchema>,
  { canManage = true, set = (_: SetFirewallRequest) => {} } = {},
) {
  const setFirewall = vi.fn((r: SetFirewallRequest) => {
    set(r);
    return {};
  });
  const keepFirewall = vi.fn((_: KeepFirewallRequest) => ({}));
  const undoFirewall = vi.fn(() => ({}));
  const transport = createRouterTransport(({ service }) => {
    service(FirewallService, {
      getFirewall: () => create(GetFirewallResponseSchema, { rules, ...answer }),
      listListeners: () =>
        create(ListListenersResponseSchema, {
          listeners: [
            { listener: { port: 3306, protocol: Protocol.TCP, program: "mysqld", user: "mysql" } },
            { listener: { port: 25565, protocol: Protocol.UDP, program: "java", user: "steve" } },
            { listener: { port: 22, protocol: Protocol.TCP, program: "sshd" }, open: true },
          ],
        }),
      setFirewall,
      keepFirewall,
      undoFirewall,
    });
  });
  const view = renderWithApi(
    <StepUpProvider>
      <WhoGetsIn nodeId="n1" canManage={canManage} />
    </StepUpProvider>,
    transport,
  );
  return { ...view, setFirewall, keepFirewall, undoFirewall };
}

describe("who gets in", () => {
  it("shows the open ports, closes one and opens another", async () => {
    const { container, setFirewall } = setup({
      state: FirewallState.ON,
      settings: { on: true, ports: [db] },
    });
    const table = await screen.findByRole("table", { name: "Open ports" });
    expect(
      within(table)
        .getAllByRole("row")
        .map((r) => r.textContent),
    ).toEqual([
      "What is openPortWho reaches itActions",
      "SSH For you, and for files over SFTP22Everyone",
      "Websites For all your sites443Everyone",
      "The office Opened here5432, TCP192.0.2.0/24Close",
    ]);
    await expectAccessible(container);
    fireEvent.click(screen.getByRole("button", { name: "Close 5432, TCP" }));
    await waitFor(() => expect(setFirewall).toHaveBeenCalledTimes(1));
    expect(setFirewall.mock.calls[0]?.[0]).toMatchObject({
      nodeId: "n1",
      settings: { on: true, ports: [] },
    });

    fireEvent.click(screen.getByRole("button", { name: "Open another port…" }));
    const dialog = await screen.findByRole("dialog", { name: "Open a port" });
    await expectAccessible(dialog);
    const form = within(dialog).getByRole("form", { name: "Open a port" });
    fireEvent.click(within(dialog).getByRole("button", { name: "Open it" }));
    expect(await within(form).findByText(/^Enter a port such as 8000/)).toBeVisible();
    fireEvent.change(within(form).getByLabelText("Port"), { target: { value: "6000-6010" } });
    fireEvent.click(within(form).getByRole("radio", { name: "UDP" }));
    fireEvent.change(within(form).getByLabelText("Only from"), {
      target: { value: "192.0.2.7, 2001:db8::1" },
    });
    fireEvent.click(within(dialog).getByRole("button", { name: "Open it" }));
    await waitFor(() => expect(setFirewall).toHaveBeenCalledTimes(2));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(setFirewall.mock.calls[1]?.[0].settings?.ports).toMatchObject([
      db,
      { port: 6000, lastPort: 6010, protocol: Protocol.UDP, from: ["192.0.2.7", "2001:db8::1"] },
    ]);
  });

  it("asks which programs stay open before it is turned on", async () => {
    const { setFirewall } = setup({ state: FirewallState.UNDECIDED, settings: { on: true } });
    expect(await screen.findByText(/did not turn it on by itself/)).toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: "Turn the firewall on…" }));
    const dialog = await screen.findByRole("dialog", { name: "Turn the firewall on" });
    fireEvent.click(
      await within(dialog).findByRole("checkbox", { name: "25565, UDP: java (steve)" }),
    );
    expect(within(dialog).getByRole("checkbox", { name: /mysqld/ })).not.toBeChecked();
    expect(within(dialog).queryByRole("checkbox", { name: /sshd/ })).toBeNull();
    await expectAccessible(dialog);
    fireEvent.click(within(dialog).getByRole("button", { name: "Turn it on and try" }));
    await waitFor(() => expect(setFirewall).toHaveBeenCalled());
    expect(setFirewall.mock.calls[0]?.[0].settings).toMatchObject({
      on: true,
      ports: [{ port: 25565, protocol: Protocol.UDP, note: "java" }],
    });
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("keeps settings that are tried, or goes back", async () => {
    const { container, keepFirewall, undoFirewall } = setup({
      state: FirewallState.OFF,
      trial: { on: true, ports: [db] },
      trialUntil: timestampFromMs(Date.now() + 100_000),
    });
    expect(await screen.findByRole("timer")).toHaveTextContent(/^1:(3\d|40) left$/);
    // What is tried is what is open now, and nothing else can be changed.
    expect(screen.getByRole("table", { name: "Open ports" })).toHaveTextContent("The office");
    expect(screen.queryByRole("button", { name: /^(Turn|Open|Close)/ })).toBeNull();
    await expectAccessible(container);
    fireEvent.click(screen.getByRole("button", { name: "Keep these settings" }));
    await waitFor(() => expect(keepFirewall).toHaveBeenCalled());
    await waitFor(() => expect(screen.getByRole("button", { name: "Go back now" })).toBeEnabled());
    fireEvent.click(screen.getByRole("button", { name: "Go back now" }));
    await waitFor(() => expect(undoFirewall).toHaveBeenCalled());
  });

  it("leaves another firewall alone, and says what to open there", async () => {
    setup({
      state: FirewallState.OTHER,
      other: "ufw",
      otherClosed: [{ port: 443, protocol: Protocol.UDP, purpose: RulePurpose.SITES }],
    });
    expect(await screen.findByText("This server has ufw")).toBeVisible();
    expect(screen.getByText(/leaves the firewall to it/)).toBeVisible();
    expect(screen.getByRole("textbox", { name: "Command" })).toHaveValue("sudo ufw allow 443/udp");
    expect(screen.queryByRole("button", { name: /^Turn/ })).toBeNull();
  });

  it("changes nothing for those who may only look", async () => {
    setup({ state: FirewallState.ON, settings: { on: true, ports: [db] } }, { canManage: false });
    expect(await screen.findByRole("table", { name: "Open ports" })).toBeVisible();
    expect(screen.queryByRole("button")).toBeNull();
  });
});

describe("the firewall's words", () => {
  it("read a port or a range", () => {
    const read = (ports: string) => {
      const p = readDraft({ ports, protocol: "tcp", from: "", note: "" });
      return p && [p.port, p.lastPort];
    };
    expect(read(" 8000 ")).toEqual([8000, 0]);
    expect(read("6000 – 6010")).toEqual([6000, 6010]);
    for (const bad of ["", "http", "80,443", "-1", "1-2-3"]) expect(read(bad)).toBeUndefined();
  });

  it("name the commands for another firewall", () => {
    const closed = [
      { port: 80, protocol: Protocol.TCP },
      { port: 443, protocol: Protocol.UDP },
    ].map((r) => create(GetFirewallResponseSchema, { rules: [r] }).rules[0]);
    const list = closed.flatMap((r) => (r ? [r] : []));
    expect(openingCommands("ufw", list)).toBe("sudo ufw allow 80/tcp && sudo ufw allow 443/udp");
    expect(openingCommands("firewalld", list)).toBe(
      "sudo firewall-cmd --permanent --add-port=80/tcp --add-port=443/udp && sudo firewall-cmd --reload",
    );
    const range = [
      create(FirewallRuleSchema, { port: 30000, lastPort: 30099, protocol: Protocol.TCP }),
    ];
    expect(openingCommands("ufw", range)).toBe("sudo ufw allow 30000:30099/tcp");
    expect(openingCommands("firewalld", range)).toContain("--add-port=30000-30099/tcp ");
  });

  it("put the ports of one purpose together", () => {
    const rule = (port: number, protocol: Protocol, purpose: RulePurpose, lastPort = 0) =>
      create(FirewallRuleSchema, { port, protocol, purpose, lastPort });
    const of = (...all: ReturnType<typeof rule>[]) => portsOf(all).map((r) => [r.name, r.ports]);
    expect(
      of(
        rule(80, Protocol.TCP, RulePurpose.SITES),
        rule(53, Protocol.TCP, RulePurpose.DNS),
        rule(443, Protocol.TCP, RulePurpose.SITES),
        rule(443, Protocol.UDP, RulePurpose.SITES),
        rule(53, Protocol.UDP, RulePurpose.DNS),
        rule(21, Protocol.TCP, RulePurpose.FTP),
        rule(30000, Protocol.TCP, RulePurpose.FTP, 30099),
      ),
    ).toEqual([
      ["Websites", "80, 443, and 443 for UDP"],
      ["Domain names", "53, with UDP"],
      ["FTP", "21, 30000–30099"],
    ]);
    expect(of(rule(1, Protocol.UDP, 99 as RulePurpose))).toEqual([["Opened here", "1 for UDP"]]);
  });

  it("write the time left", () => {
    expect(timeLeft(103_400)).toBe("1:44");
    expect(timeLeft(-5)).toBe("0:00");
  });
});
