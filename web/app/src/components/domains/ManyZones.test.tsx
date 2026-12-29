// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  type ChangeRecordsRequest,
  ChangeRecordsResponseSchema,
  ListAllZonesResponseSchema,
  type ZoneOfProjectSchema,
  ZoneService,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { ManyZones } from "./ManyZones.tsx";

const old = "192.0.2.10";
const zone = (
  id: string,
  name: string,
  customerName: string,
  address = old,
): MessageInitShape<typeof ZoneOfProjectSchema> => ({
  id,
  name,
  version: 3,
  records: 4,
  addresses: [address],
  projectId: `p-${id}`,
  projectName: customerName.toLowerCase(),
  customerName,
  canChange: id !== "look",
});

const zones = [
  zone("a", "anna.example", "Anna"),
  zone("b", "berta.example", "Berta"),
  zone("c", "carl.example", "Carl", "198.51.100.1"),
  zone("d", "dora.example", "Dora"),
  zone("look", "eva.example", "Eva"),
];

/** Knows of a change in anna and berta, of none in carl, and refuses dora. */
function server() {
  const calls = { changed: [] as ChangeRecordsRequest[], lists: [] as string[] };
  const transport = createRouterTransport(({ service }) => {
    service(ZoneService, {
      listAllZones: (r) => {
        calls.lists.push(r.resellerId);
        return create(ListAllZonesResponseSchema, { zones });
      },
      changeRecords: (r) => {
        calls.changed.push(r);
        if (r.zoneId === "d") throw new ConnectError("the name www is a CNAME", Code.Aborted);
        const back = r.change.case === "takeBack";
        const [gone, come] = back ? ["203.0.113.7", old] : [old, "203.0.113.7"];
        return create(ChangeRecordsResponseSchema, {
          zone: { id: r.zoneId, version: r.try ? 3 : back ? 5 : 4 },
          ...(r.zoneId !== "c" && {
            gone: [{ name: "@", type: "A", ttl: 3600, data: gone }],
            come: [{ name: "@", type: "A", ttl: 3600, data: come }],
          }),
        });
      },
    });
  });
  return { calls, transport };
}

const type = (label: string, value: string) =>
  fireEvent.change(screen.getByLabelText(label), { target: { value } });
const click = (name: string | RegExp) => fireEvent.click(screen.getByRole("button", { name }));
const chooseAll = async () =>
  fireEvent.click(await screen.findByRole("checkbox", { name: "Choose all that are shown" }));

describe("the domains of all projects", () => {
  it("are found by name, customer and address, and only some can be changed", async () => {
    const { calls, transport } = server();
    const { container } = renderWithApi(<ManyZones resellerId="agency" whose />, transport);
    const list = await screen.findByRole("list", { name: "Domains" });
    expect(within(list).getAllByRole("listitem")).toHaveLength(5);
    expect(within(list).getByText("Anna · project anna · leads to 192.0.2.10")).toBeVisible();
    expect(screen.getByRole("checkbox", { name: "Choose eva.example" })).toBeDisabled();
    expect(calls.lists).toEqual(["agency"]);
    await expectAccessible(container);
    type("Search", "berta");
    expect(within(list).getAllByRole("listitem")).toHaveLength(1);
    type("Search", "");
    expect(
      within(screen.getByLabelText("Leads to"))
        .getAllByRole("option")
        .map((o) => o.textContent),
    ).toEqual(["Anywhere", "192.0.2.10 (4 domains)", "198.51.100.1 (1 domain)"]);
    type("Leads to", "198.51.100.1");
    expect(within(list).getAllByRole("listitem")).toHaveLength(1);
    // The address that they look for is most likely the one to change.
    expect(screen.getByLabelText("Old address")).toHaveValue("198.51.100.1");
  });

  it("change together, after somebody has seen how, and go back together", async () => {
    const { calls, transport } = server();
    const { container } = renderWithApi(<ManyZones />, transport);
    await chooseAll();
    expect(screen.getByText("4 chosen")).toBeVisible();
    click("See what changes in 4 domains");
    expect(await screen.findByText("Enter both addresses.")).toBeVisible();
    type("Old address", old);
    type("New address", "203.0.113.7");
    click("See what changes in 4 domains");

    const what = await screen.findByRole("list", { name: "What changes" });
    expect(within(what).getAllByText(/example$/)).toHaveLength(2);
    expect(within(what).getAllByText(/@ A 192\.0\.2\.10/)[0]?.textContent).toBe(
      "− Goes: @ A 192.0.2.10",
    );
    expect(within(what).getAllByText(/@ A 203\.0\.113\.7/)).toHaveLength(2);
    expect(screen.getByText("Nothing changes in carl.example.")).toBeVisible();
    expect(screen.getByText("dora.example: The name www is a CNAME.")).toBeVisible();
    expect(calls.changed.every((r) => r.try)).toBe(true);
    await expectAccessible(container);

    calls.changed.length = 0;
    click("Change 2 domains");
    expect(await screen.findByText(/^2 domains are changed\./)).toBeVisible();
    expect(calls.changed.map((r) => [r.zoneId, r.try, r.change.case])).toEqual([
      ["a", false, "address"],
      ["b", false, "address"],
    ]);
    // The list is read again.
    expect(calls.lists).toHaveLength(2);

    calls.changed.length = 0;
    click("Take it back");
    expect(await screen.findByText("All is as before in 2 domains.")).toBeVisible();
    expect(calls.changed.map((r) => [r.zoneId, r.change])).toEqual([
      ["a", { case: "takeBack", value: 4 }],
      ["b", { case: "takeBack", value: 4 }],
    ]);
    expect(screen.queryByRole("button", { name: "Take it back" })).toBeNull();
  });

  it("get a record, or lose one", async () => {
    const { calls, transport } = server();
    renderWithApi(<ManyZones />, transport);
    expect(await screen.findByRole("button", { name: "Choose domains first" })).toBeDisabled();
    fireEvent.click(screen.getByRole("checkbox", { name: "Choose anna.example" }));
    fireEvent.click(screen.getByRole("radio", { name: /^Set a record/ }));
    type("Type", "MX");
    click("See what changes in 1 domain");
    expect(await screen.findByText("Enter what the record says.")).toBeVisible();
    type("Mail server", "mail.example.org");
    click("See what changes in 1 domain");
    await screen.findByRole("list", { name: "What changes" });
    // Without another word, it is remembered for as long as the one before.
    expect(calls.changed[0]?.change).toMatchObject({
      case: "set",
      value: { name: "@", type: "MX", ttl: 0, data: "10 mail.example.org" },
    });
    click("Leave them as they are");

    fireEvent.click(screen.getByRole("radio", { name: /^Take a record out/ }));
    type("Type", "TXT");
    type("Name", "www");
    type("Only the one that says", "hello");
    click("See what changes in 1 domain");
    await waitFor(() => expect(calls.changed).toHaveLength(2));
    expect(calls.changed[1]?.change).toMatchObject({
      case: "remove",
      value: { name: "www", type: "TXT", data: "hello" },
    });
  });

  it("do not change if they are like that already", async () => {
    const { transport } = server();
    renderWithApi(<ManyZones />, transport);
    fireEvent.click(await screen.findByRole("checkbox", { name: "Choose carl.example" }));
    type("Old address", old);
    type("New address", "203.0.113.7");
    click("See what changes in 1 domain");
    expect(
      await screen.findByText("Nothing changes: all of them are like that already."),
    ).toBeVisible();
    expect(screen.queryByRole("button", { name: /^Change \d/ })).toBeNull();
    click("Back");
    expect(screen.getByLabelText("Old address")).toHaveValue(old);
  });
});
