// SPDX-License-Identifier: AGPL-3.0-only

import { createRouterTransport } from "@connectrpc/connect";
import { screen, within } from "@testing-library/react";
import { Tag } from "lucide-react";
import type { ReactNode } from "react";
import { describe, expect, it } from "vitest";
import { PageTabs } from "./MainMenu.tsx";
import { ProjectNav } from "./panel/ProjectNav.tsx";
import { renderWithApi } from "./test-utils.tsx";

const products = {
  label: "Products",
  icon: Tag,
  to: "/console/sales",
  tabs: [
    { label: "Products", to: "/console/sales" },
    { label: "Vouchers", to: "/console/sales/vouchers" },
  ],
};

describe("a row of sections", () => {
  // The address of the first section is the beginning of the others'.
  it.each<[string, string, ReactNode, string]>([
    [
      "an entry of the menu",
      "/console/sales/vouchers",
      <PageTabs key="t" entry={products} open="/console/sales/vouchers" />,
      "Vouchers",
    ],
    [
      "a project",
      "/panel/projects/p1/files",
      <ProjectNav key="p" projectId="p1" name="shoes" current="files" />,
      "Files and access",
    ],
  ])("has one open section, on the page of %s", async (_, at, page, open) => {
    renderWithApi(
      page,
      createRouterTransport(() => {}),
      at,
    );
    const row = within(await screen.findByRole("navigation", { name: /^Sections of / }));
    const current = row.getAllByRole("link").filter((l) => l.hasAttribute("aria-current"));
    expect(current.map((l) => l.textContent)).toEqual([open]);
  });
});
