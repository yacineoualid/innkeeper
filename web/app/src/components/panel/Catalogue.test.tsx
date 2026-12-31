// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { createRouterTransport } from "@connectrpc/connect";
import { CatalogAppSchema, CatalogService } from "@innkeeper/api";
import { screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { CatalogueCard } from "./Catalogue.tsx";

const mib = 1n << 20n;
const ghost = create(CatalogAppSchema, {
  id: "ghost",
  name: "Ghost",
  summary: "A blog and newsletter, with an editor and members.",
  website: "https://ghost.org",
  licence: "MIT",
  revision: 1,
  memoryBytes: 700n * mib,
  diskBytes: 1800n * mib,
});

const api = () =>
  createRouterTransport(({ service }) => {
    service(CatalogService, {
      listCatalogApps: () => ({ apps: [ghost, { ...ghost, id: "umami", name: "Umami" }] }),
    });
  });

describe("CatalogueCard", () => {
  it("lists the apps with what they need, and leads to the page that installs each", async () => {
    const { container } = renderWithApi(<CatalogueCard projectId="a1" canManage />, api());
    const list = await screen.findByRole("list", { name: "App catalogue" });
    expect(within(list).getAllByRole("listitem")).toHaveLength(2);
    expect(list).toHaveTextContent("About 700 MiB of memory and 1.8 GiB of disk space");
    expect(within(list).getByRole("link", { name: "Ghost's website" })).toHaveAttribute(
      "href",
      "https://ghost.org",
    );
    expect(within(list).getByRole("link", { name: "Install Umami" })).toHaveAttribute(
      "href",
      "/panel/projects/a1/new-site/umami",
    );
    await expectAccessible(container);
  });

  it("installs nothing for those who may only look", async () => {
    renderWithApi(<CatalogueCard projectId="a1" canManage={false} />, api());
    await screen.findByRole("list", { name: "App catalogue" });
    await waitFor(() => expect(screen.queryByRole("link", { name: /^Install/ })).toBeNull());
  });
});
