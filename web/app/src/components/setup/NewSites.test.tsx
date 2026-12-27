// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import { NewSiteDomainSchema, SiteAddressService } from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, it } from "vitest";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { NewSites } from "./NewSites.tsx";

const records = [
  { name: "*.sites.example.com", type: "A", value: "192.0.2.10" },
  { name: "*.sites.example.com", type: "AAAA", value: "2001:db8::10" },
];

function show(domain: MessageInitShape<typeof NewSiteDomainSchema>, canManage = true) {
  const now = { domain: create(NewSiteDomainSchema, domain) };
  const calls = { set: [] as string[], looked: 0 };
  const page = renderWithApi(
    <NewSites canManage={canManage} />,
    createRouterTransport(({ service }) => {
      service(SiteAddressService, {
        getNewSiteDomain: () => now,
        setNewSiteDomain: (r) => {
          calls.set.push(r.domain);
          if (r.domain === "co.uk") throw new ConnectError("not yours", Code.InvalidArgument);
          now.domain = create(NewSiteDomainSchema, r.domain ? { domain: r.domain, records } : {});
          return now;
        },
        lookAtNewSiteDomain: () => {
          calls.looked++;
          now.domain = create(NewSiteDomainSchema, { ...now.domain, leadsHere: true });
          return now;
        },
      });
    }),
  );
  return { ...page, calls };
}

it("takes a domain, says what its DNS needs, and looks until it leads here", async () => {
  const { calls, container } = show({});
  fireEvent.click(await screen.findByRole("button", { name: "Use a domain of yours" }));
  const form = within(screen.getByRole("form", { name: "Domain for new sites" }));
  fireEvent.change(form.getByLabelText("Domain"), { target: { value: "co.uk" } });
  fireEvent.click(form.getByRole("button", { name: "Save" }));
  expect(await screen.findByText("Not yours.")).toBeVisible();
  fireEvent.change(form.getByLabelText("Domain"), { target: { value: "sites.example.com" } });
  fireEvent.click(form.getByRole("button", { name: "Save" }));
  expect(await screen.findByText("Does not lead here")).toBeVisible();
  const list = within(screen.getByRole("list", { name: "Records to enter" }));
  expect(list.getAllByRole("listitem").map((l) => l.textContent)).toEqual([
    "*.sites.example.com A 192.0.2.10",
    "*.sites.example.com AAAA 2001:db8::10",
  ]);
  await expectAccessible(container);
  fireEvent.click(screen.getByRole("button", { name: "Look again" }));
  expect(await screen.findByText("Leads here")).toBeVisible();
  expect(screen.queryByRole("list")).toBeNull();
  // And back to none.
  fireEvent.click(screen.getByRole("button", { name: "Change the domain" }));
  fireEvent.change(screen.getByLabelText("Domain"), { target: { value: "" } });
  fireEvent.click(screen.getByRole("button", { name: "Save" }));
  expect(await screen.findByText(/a free service that somebody else runs/)).toBeVisible();
  await waitFor(() =>
    expect(calls).toEqual({ set: ["co.uk", "sites.example.com", ""], looked: 1 }),
  );
});

it("says where it leads instead, and how certificates come", async () => {
  const elsewhere = show({
    domain: "sites.example.com",
    found: ["198.51.100.1"],
    problem: "the lookup failed: timeout",
    records,
    sites: 1,
  });
  expect(await screen.findByText(/^It leads to 198.51.100.1 now\. Enter these/)).toBeVisible();
  expect(screen.getByText("The lookup failed: timeout.")).toBeVisible();
  expect(
    screen.getByText(/^One site has an address there\. Each gets a certificate/),
  ).toBeVisible();
  elsewhere.unmount();
  show({ domain: "sites.example.com", leadsHere: true, oneCertificate: true, sites: 7 }, false);
  expect(await screen.findByText(/^7 sites have an address there\. One certificate/)).toBeVisible();
  // Whoever only reads changes nothing.
  expect(screen.queryByRole("button")).toBeNull();
});
