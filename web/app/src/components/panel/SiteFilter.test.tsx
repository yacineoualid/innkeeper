// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { createRouterTransport } from "@connectrpc/connect";
import {
  GetSiteRulesResponseSchema,
  ListSiteAttacksResponseSchema,
  type SetSiteRulesRequest,
  SetSiteRulesResponseSchema,
  SiteFilterMode,
  SiteKind,
  type SiteRules,
  SiteRulesSchema,
  SiteSchema,
  SiteService,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, it } from "vitest";
import { describeRule, describeWhere } from "../../lib/siterules.ts";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { SiteRulesPage } from "./SiteRules.tsx";

function api(first: SiteRules) {
  let rules = first;
  const asked: SetSiteRulesRequest[] = [];
  let looked = 0;
  const transport = createRouterTransport(({ service }) => {
    service(SiteService, {
      getSiteRules: () => create(GetSiteRulesResponseSchema, { rules, version: 1n }),
      setSiteRules: (req) => {
        asked.push(req);
        rules = req.rules ?? rules;
        return create(SetSiteRulesResponseSchema, { rules, version: 1n });
      },
      listSiteAttacks: () => {
        looked++;
        return create(ListSiteAttacksResponseSchema, {
          attacks: [
            {
              at: timestampFromDate(new Date("2026-12-26T04:00:00Z")),
              from: "198.51.100.7",
              method: "GET",
              path: "/search",
              times: 3,
              signs: [
                { rule: 942100, where: "field q" },
                { rule: 942190, where: "field q" },
                { rule: 941100, where: "header User-Agent" },
              ],
            },
          ],
        });
      },
    });
  });
  return { transport, asked, looked: () => looked };
}

const shop = create(SiteSchema, { id: "s1", name: "shop", kind: SiteKind.PHP });

it("is off at first, and tells before it refuses", async () => {
  const { transport, asked, looked } = api(create(SiteRulesSchema));
  renderWithApi(<SiteRulesPage site={shop} canManage onBack={() => {}} />, transport);
  const mode = await screen.findByLabelText("What looks like an attack");
  expect(mode).toHaveValue(String(SiteFilterMode.UNSPECIFIED));
  expect(looked()).toBe(0);
  fireEvent.change(mode, { target: { value: String(SiteFilterMode.TELL) } });
  await waitFor(() => expect(asked[0]?.rules?.filter?.mode).toBe(SiteFilterMode.TELL));
  expect(await screen.findByRole("list", { name: "Attacks on shop" })).toBeInTheDocument();
});

it("lists attacks, and makes exceptions", async () => {
  const { transport, asked } = api(
    create(SiteRulesSchema, { filter: { mode: SiteFilterMode.REFUSE } }),
  );
  const { container } = renderWithApi(
    <SiteRulesPage site={shop} canManage onBack={() => {}} />,
    transport,
  );
  const list = await screen.findByRole("list", { name: "Attacks on shop" });
  expect(list).toHaveTextContent(
    "GET /searchLet in3 timesA question for the database, in the field q (rules 942100, 942190)",
  );
  expect(list).toHaveTextContent("from 198.51.100.7");
  await expectAccessible(container);
  fireEvent.click(within(list).getByRole("button", { name: "GET /search was no attack" }));
  await waitFor(() => expect(asked).toHaveLength(1));
  expect(asked[0]?.rules?.filter?.mode).toBe(SiteFilterMode.REFUSE);
  expect(asked[0]?.rules?.filter?.exceptions.map((e) => [e.rule, e.path])).toEqual([
    [942100, "/search"],
    [942190, "/search"],
    [941100, "/search"],
  ]);
  const exceptions = await screen.findByRole("list", { name: "Exceptions of shop" });
  expect(screen.getByText("No attack")).toBeInTheDocument();
  fireEvent.click(
    within(exceptions).getByRole("button", {
      name: "Remove the exception for rule 942100 at /search",
    }),
  );
  await waitFor(() => expect(asked).toHaveLength(2));
  expect(asked[1]?.rules?.filter?.exceptions).toHaveLength(2);
});

it("is not offered for a static site", async () => {
  const { transport } = api(create(SiteRulesSchema));
  renderWithApi(
    <SiteRulesPage
      site={create(SiteSchema, { id: "s2", name: "files", kind: SiteKind.STATIC })}
      canManage
      onBack={() => {}}
    />,
    transport,
  );
  await screen.findByText("Where paths lead");
  expect(screen.queryByText("Filter for attacks")).toBeNull();
});

it("has a word for each sign", () => {
  for (const rule of [911100, 913100, 920440, 921110, 930100, 931100, 932160, 933100, 934100]) {
    expect(describeRule(rule)).not.toBe("Something unusual");
  }
  expect(describeRule(1)).toBe("Something unusual");
  expect(
    [
      "field a b",
      "cookie x",
      "header Referer",
      "header User-Agent",
      "name of a file",
      "address",
      "request",
    ].map(describeWhere),
  ).toEqual([
    "in the field a b",
    "in the cookie x",
    "in the header Referer",
    "in the browser’s name",
    "in the name of a file",
    "in the address",
    "in the request",
  ]);
});
