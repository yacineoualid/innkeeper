// SPDX-License-Identifier: AGPL-3.0-only

import type { MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromMs } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  AgainService,
  DomainRenewal,
  EndingService,
  HostingService,
  type LeadOwnDomainRequest,
  type OwnDomainSchema,
  OwnDomainService,
  OwnDomainState,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { StepUpProvider } from "../StepUp.tsx";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { OwnDomains } from "./OwnDomains.tsx";

type Fields = MessageInitShape<typeof OwnDomainSchema>;

const domain = (
  id: string,
  { state = OwnDomainState.THERE, locked = true, renewal = DomainRenewal.RENEWS } = {},
): Fields => ({
  id,
  name: `${id}.example`,
  state,
  leads: { nameServers: ["ns1.old.example", "ns2.old.example"] },
  endsAt: timestampFromMs(Date.UTC(2028, 0, id.charCodeAt(0) - 96, 12)),
  locked,
  lockable: true,
  renewal,
  subscriptionId: `s-${id}`,
});

function show(domains: Fields[], canManage = true) {
  const calls = {
    led: [] as LeadOwnDomainRequest[],
    locks: [] as string[],
    ended: [] as string[],
    lists: 0,
  };
  const transport = createRouterTransport(({ service }) => {
    service(OwnDomainService, {
      listOwnDomains: () => {
        calls.lists++;
        return { domains };
      },
      leadOwnDomain: (r) => {
        calls.led.push(r);
        if (r.id === "b") throw new ConnectError("the registrar refuses this", Code.Aborted);
        return {};
      },
      lockOwnDomain: (r) => {
        calls.locks.push(`${r.id} ${r.locked}`);
        return {};
      },
    });
    service(EndingService, {
      planEnding: (r) => {
        calls.ended.push(`${r.customerId} ${r.subscriptionId}`);
        return {};
      },
      takeBackEnding: (r) => {
        calls.ended.push(`${r.subscriptionId} goes on`);
        return {};
      },
    });
    service(HostingService, {
      listAccounts: () => ({
        accounts: [
          { id: "p1", name: "bakery", customerId: "c1" },
          { id: "p3", name: "others", customerId: "c2" },
        ],
      }),
    });
    service(AgainService, { listGoods: () => ({}) });
  });
  const view = renderWithApi(
    <StepUpProvider>
      <OwnDomains customerId="c1" title="Your domains" canManage={canManage} />
    </StepUpProvider>,
    transport,
  );
  return { calls, view };
}

const three = [domain("a"), domain("b"), domain("c", { locked: false })];
const open = async () => {
  fireEvent.click(await screen.findByRole("button", { name: "Change several at once…" }));
  fireEvent.click(screen.getByRole("checkbox", { name: "Choose all that are shown" }));
  return within(screen.getByRole("form", { name: "Several domains at once" }));
};
const pick = (name: RegExp) => fireEvent.click(screen.getByRole("radio", { name }));

describe("several registered domains", () => {
  it("lead to other name servers, and it says where that did not work", async () => {
    const { calls, view } = show(three);
    const form = await open();
    await expectAccessible(view.container);
    fireEvent.click(form.getByRole("button", { name: "Do it for 3 domains" }));
    expect(await form.findByText("Enter two name servers or more.")).toBeVisible();
    fireEvent.change(form.getByLabelText("Name servers"), {
      target: { value: "ns1.new.example\nns2.new.example" },
    });
    fireEvent.click(form.getByRole("button", { name: "Do it for 3 domains" }));
    expect(await form.findByText(/^2 domains: done\./)).toBeVisible();
    expect(form.getByText("b.example: The registrar refuses this.")).toBeVisible();
    expect(calls.led.map((r) => [r.customerId, r.id, r.nameServers.length, r.projectId])).toEqual([
      ["c1", "a", 2, ""],
      ["c1", "b", 2, ""],
      ["c1", "c", 2, ""],
    ]);
    // Only the one that did not work is still chosen, and the list is read again.
    expect(form.getByText("1 chosen")).toBeVisible();
    expect(calls.lists).toBe(2);
  });

  it("lead to a project of the same customer", async () => {
    const { calls } = show(three);
    const form = await open();
    await form.findByRole("option", { name: "The project bakery" });
    expect(form.queryByRole("option", { name: "The project others" })).toBeNull();
    fireEvent.change(form.getByLabelText("Where to"), { target: { value: "p1" } });
    fireEvent.click(form.getByRole("button", { name: "Do it for 3 domains" }));
    await waitFor(() => expect(calls.led).toHaveLength(3));
    expect(calls.led[0]).toMatchObject({ projectId: "p1", nameServers: [] });
  });

  it("are locked where that makes a difference", async () => {
    const { calls } = show(three);
    const form = await open();
    pick(/^Lock them/);
    expect(form.getByText("It makes no difference for a.example, b.example.")).toBeVisible();
    fireEvent.click(form.getByRole("button", { name: "Do it for 1 domain" }));
    await waitFor(() => expect(calls.locks).toEqual(["c true"]));
  });

  it("run out, or are renewed after all", async () => {
    const { calls } = show([...three, domain("d", { renewal: DomainRenewal.ENDS })]);
    const form = await open();
    pick(/^Do not renew them/);
    expect(form.getByText(/^The contracts for 3 domains end\./)).toHaveTextContent(
      "The first runs out on January 1, 2028.",
    );
    fireEvent.click(form.getByRole("button", { name: "Do it for 3 domains" }));
    await waitFor(() => expect(calls.ended).toEqual(["c1 s-a", "c1 s-b", "c1 s-c"]));
    fireEvent.click(screen.getByRole("checkbox", { name: "Choose all that are shown" }));
    pick(/^Renew them after all/);
    fireEvent.click(form.getByRole("button", { name: "Do it for 1 domain" }));
    await waitFor(() => expect(calls.ended[3]).toBe("s-d goes on"));
  });

  it("is not offered for one, or to somebody who may only look", async () => {
    const one = show([domain("a"), domain("b", { state: OwnDomainState.LEFT })]);
    await screen.findByRole("link", { name: "a.example" });
    expect(screen.queryByRole("button", { name: /several/ })).toBeNull();
    one.view.unmount();
    show(three, false);
    await screen.findByRole("link", { name: "a.example" });
    expect(screen.queryByRole("button", { name: /several/ })).toBeNull();
  });
});
