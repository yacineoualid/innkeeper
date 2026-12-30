// SPDX-License-Identifier: AGPL-3.0-only

import { createRouterTransport } from "@connectrpc/connect";
import { screen, within } from "@testing-library/react";
import type { ReactNode } from "react";
import { describe, expect, it } from "vitest";
import { AnswersHead } from "./answers/Sections.tsx";
import { ProjectNav } from "./panel/ProjectNav.tsx";
import { SalesPage } from "./sales/SalesPage.tsx";
import { renderWithApi } from "./test-utils.tsx";

describe("a row of sections", () => {
  // The address of the first section is the beginning of the others'.
  it.each<[string, string, ReactNode, string]>([
    ["sales", "/console/sales/bills", <SalesPage key="s" section="bills" canManage />, "Bills"],
    [
      "a project",
      "/panel/projects/p1/files",
      <ProjectNav key="p" projectId="p1" name="shoes" current="files" />,
      "Files and access",
    ],
    ["answers", "/console/answers/news", <AnswersHead key="a" current="news" />, "News"],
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
