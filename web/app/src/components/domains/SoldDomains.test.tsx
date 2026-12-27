// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromMs } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  DomainKey,
  RegistrarKind,
  SoldDomainSchema,
  SoldDomainService,
  SoldDomainState,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { SoldDomains } from "./SoldDomains.tsx";

type Fields = Omit<MessageInitShape<typeof SoldDomainSchema>, "$typeName" | "$unknown">;

const domain = (name: string, more: Fields = {}): Fields => ({
  id: name,
  name,
  state: SoldDomainState.ACTIVE,
  customerId: "c1",
  customerName: "Annas Bakery",
  projectId: "p1",
  projectName: "annas",
  registrar: RegistrarKind.OPENPROVIDER,
  orderedAt: timestampFromMs(Date.UTC(2027, 0, 4, 10)),
  endsAt: timestampFromMs(Date.UTC(2028, 0, 4, 10)),
  key: DomainKey.THERE,
  ...more,
});

function server(domains: Fields[], refuse?: ConnectError) {
  let all = domains;
  const calls = { retried: [] as string[], given: [] as string[] };
  const transport = createRouterTransport(({ service }) => {
    service(SoldDomainService, {
      listSoldDomains: () => ({ domains: all.map((d) => create(SoldDomainSchema, d)) }),
      retrySoldDomain: (req) => {
        calls.retried.push(req.id);
        all = all.map((d) => (d.id === req.id ? { ...d, stuck: false, problem: "" } : d));
        return {};
      },
      giveUpSoldDomain: (req) => {
        if (refuse) throw refuse;
        calls.given.push(req.id);
        all = all.map((d) =>
          d.id === req.id ? { ...d, state: SoldDomainState.LOST, stuck: false } : d,
        );
        return {};
      },
    });
  });
  return { calls, transport };
}

describe("the domains of customers", () => {
  it("says what waits for the staff, and what they can do", async () => {
    const s = server([
      domain("tulips.de", {
        state: SoldDomainState.ORDERED,
        stuck: true,
        problem: "there is not enough money in your account at Openprovider. Put some in",
      }),
      domain("roses.com", { state: SoldDomainState.ASKED, problem: "it goes on at the registry" }),
      domain("annas.example", {
        trial: true,
        projectId: "",
        projectName: "",
        nameServers: ["ns1.x.example", "ns2.x.example"],
        key: DomainKey.REFUSED,
        proofBy: timestampFromMs(Date.UTC(2027, 0, 19, 10)),
        holderEmail: "anna@example.com",
      }),
    ]);
    const { container } = renderWithApi(<SoldDomains canManage />, s.transport);
    const way = await screen.findByRole("list", { name: "On their way" });
    const [first, second] = within(way).getAllByRole("listitem");
    expect(first).toHaveTextContent(/tulips\.de\s*Needs you/);
    expect(first).toHaveTextContent("There is not enough money in your account at Openprovider.");
    expect(second).toHaveTextContent(/roses\.com\s*Being registered/);
    const there = screen.getByRole("list", { name: "Registered" });
    expect(there).toHaveTextContent(
      "Until January 4, 2028, at Openprovider, for trying out, DNS at ns1.x.example, ns2.x.example",
    );
    expect(there).toHaveTextContent("has to confirm anna@example.com by January 19, 2027");
    expect(there).toHaveTextContent("so its DNS is not signed");
    expect(within(there).queryByRole("button")).toBeNull();
    // Ten or fewer need no search.
    expect(screen.queryByLabelText("Find one")).toBeNull();
    await expectAccessible(container);

    fireEvent.click(screen.getByRole("button", { name: "Go on now: tulips.de" }));
    await waitFor(() => expect(screen.queryByText("Needs you")).toBeNull());
    expect(s.calls.retried).toEqual(["tulips.de"]);

    fireEvent.click(screen.getByRole("button", { name: "Give up…: tulips.de" }));
    expect(screen.getByText(/the money for it goes back to Annas Bakery/)).toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
    fireEvent.click(screen.getByRole("button", { name: "Give up…: tulips.de" }));
    fireEvent.click(screen.getByRole("button", { name: "Give up tulips.de" }));
    expect(await screen.findByText("Over (1)")).toBeVisible();
    expect(s.calls.given).toEqual(["tulips.de"]);
    expect(within(way).getAllByRole("listitem")).toHaveLength(1);
  });

  it("does not give up one that is there, and leaves readers without buttons", async () => {
    const waits = domain("tulips.de", { state: SoldDomainState.ASKED });
    const s = server(
      [waits],
      new ConnectError("this domain is registered already", Code.FailedPrecondition),
    );
    const view = renderWithApi(<SoldDomains canManage />, s.transport);
    fireEvent.click(await screen.findByRole("button", { name: "Give up…: tulips.de" }));
    fireEvent.click(screen.getByRole("button", { name: "Give up tulips.de" }));
    expect(await screen.findByText("This domain is registered already.")).toBeVisible();
    view.unmount();
    renderWithApi(<SoldDomains canManage={false} />, server([waits]).transport);
    expect(await screen.findByText("tulips.de")).toBeVisible();
    expect(screen.queryByRole("button")).toBeNull();
  });

  it("finds one among many, and shows some at first", async () => {
    const many = Array.from({ length: 60 }, (_, i) =>
      domain(`d${String(i).padStart(2, "0")}.example`),
    );
    many.push(domain("zebra.example", { customerName: "Zoo" }));
    renderWithApi(<SoldDomains canManage />, server(many).transport);
    const items = async () =>
      within(await screen.findByRole("list", { name: "Registered" })).getAllByRole("listitem");
    expect(await items()).toHaveLength(50);
    fireEvent.change(screen.getByLabelText("Find one"), { target: { value: " zoo" } });
    expect(await items()).toHaveLength(1);
    fireEvent.change(screen.getByLabelText("Find one"), { target: { value: "nothing" } });
    expect(screen.getByText("Nothing fits.")).toBeVisible();
    fireEvent.change(screen.getByLabelText("Find one"), { target: { value: "" } });
    fireEvent.click(screen.getByRole("button", { name: "Show all 61" }));
    expect(await items()).toHaveLength(61);
  });

  it("is not there without any", async () => {
    renderWithApi(
      <>
        <SoldDomains canManage />
        <p>below</p>
      </>,
      server([]).transport,
    );
    expect(await screen.findByText("below")).toBeVisible();
    await new Promise((r) => setTimeout(r, 50));
    expect(screen.queryByText("Domains of your customers")).toBeNull();
  });
});
