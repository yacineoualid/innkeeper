// SPDX-License-Identifier: AGPL-3.0-only

import { readFileSync } from "node:fs";
import { createRouterTransport } from "@connectrpc/connect";
import { fireEvent, screen, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { callsOf, type Document, example, typeOf } from "../../lib/openapi.ts";
import { renderWithApi } from "../test-utils.tsx";
import { Interface } from "./Interface.tsx";

// The real one, as the control plane has it.
const doc = JSON.parse(readFileSync("../../gen/openapi/innkeeper.json", "utf8")) as Document;

function show(whose: "host" | "reseller" | "customer", ok = true) {
  vi.stubGlobal("fetch", async () => ({ ok, json: async () => doc }));
  renderWithApi(
    <Interface whose={whose} />,
    createRouterTransport(() => {}),
  );
}
afterEach(() => vi.unstubAllGlobals());

const open = (line: RegExp) => {
  const details = screen.getByText(line).closest("details") as HTMLDetailsElement;
  details.open = true;
  fireEvent(details, new Event("toggle"));
  return details;
};

describe("what programs can call", () => {
  it("shows the calls by area, and finds them", async () => {
    show("host");
    const dns = await screen.findByRole("list", { name: "DNS" });
    expect(within(dns).getAllByText("/zones/{zoneId}/records")).toHaveLength(3);
    fireEvent.change(screen.getByLabelText("Find"), { target: { value: "zones record post" } });
    expect(screen.getAllByRole("list").map((l) => l.getAttribute("aria-label"))).toEqual(["DNS"]);
    fireEvent.change(screen.getByLabelText("Find"), { target: { value: "xyzzy" } });
    expect(screen.getByText("There is nothing with these words.")).toBeVisible();
  });

  it("says what a call needs, takes and gives", async () => {
    show("host");
    await screen.findByRole("list", { name: "DNS" });
    const call = open(/^Adds one record to a zone/);
    expect(within(call).getByText(/for DNS\./)).toHaveTextContent("Needs see and change for DNS.");
    expect(
      within(within(call).getByRole("list", { name: "In the path" })).getByText("zoneId"),
    ).toBeVisible();
    const sent = within(call).getByRole("list", { name: "What is sent" });
    const record = within(sent).getByText("record").closest("details") as HTMLDetailsElement;
    record.open = true;
    fireEvent(record, new Event("toggle"));
    expect(within(sent).getByText(/Such as "A" or "MX"\./)).toBeVisible();
    expect(within(call).getByText(/curl -X POST/)).toHaveTextContent(
      `/api/v1/zones/{zoneId}/records' \\ -H "Authorization: Bearer $KEY"`,
    );
  });

  it("shows resellers what is for them", async () => {
    show("reseller");
    await screen.findByRole("list", { name: "DNS" });
    expect(screen.getByText("/bills")).toBeVisible();
    expect(screen.queryByRole("list", { name: "Servers" })).toBeNull();
    expect(open(/^Returns a customer's bills/)).not.toHaveTextContent(/single project/);
  });

  it("shows customers what is for them", async () => {
    show("customer");
    await screen.findByRole("list", { name: "DNS" });
    expect(screen.queryByRole("list", { name: "Tickets" })).toBeNull();
    expect(screen.queryByText("/bills")).toBeNull();
    expect(screen.getByText("/customers/{customerId}/bills")).toBeVisible();
    expect(open(/^Returns a customer's bills/)).toHaveTextContent(
      /not for a program of a single project/,
    );
  });

  it("says so if it cannot be loaded", async () => {
    show("host", false);
    expect(await screen.findByText(/could not be loaded/)).toBeVisible();
  });
});

describe("the description", () => {
  it("has words for each kind of value", () => {
    for (const [name, want] of [
      ["Site.domains", "list of Domain"],
      ["Site.createdAt", "time"],
      ["Site.cacheSeconds", "whole number"],
      ["Site.locked", "true or false"],
      ["Paper.content", "file, in base64"],
      ["Money.units", "whole number, as text"],
    ] as const) {
      const [of, field] = name.split(".") as [string, string];
      const s = doc.components.schemas[of]?.properties?.[field];
      expect(s && typeOf(doc, s), name).toBe(want);
    }
  });
  it("gives an example for each call", () => {
    for (const [, calls] of callsOf(doc, "host"))
      for (const c of calls) {
        const text = example(c, "https://x", doc);
        expect(text).toMatch(/^curl( -X (POST|PUT|PATCH|DELETE))? 'https:\/\/x\//);
        const body = /-d '(.*)'$/.exec(text)?.[1];
        if (body) expect(() => JSON.parse(body), text).not.toThrow();
      }
  });
});
