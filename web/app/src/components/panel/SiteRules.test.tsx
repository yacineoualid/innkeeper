// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  GetSiteRulesResponseSchema,
  type SetSiteRulesRequest,
  SetSiteRulesResponseSchema,
  SiteAccessKind,
  SiteKind,
  type SiteRules,
  SiteRulesSchema,
  SiteSchema,
  SiteService,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, it } from "vitest";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { SiteRulesPart } from "./SiteRules.tsx";

const blog = create(SiteSchema, {
  id: "s1",
  name: "blog",
  kind: SiteKind.STATIC,
  documentRoot: "/home/alice/sites/blog/public",
});

function api(first: SiteRules, fail?: ConnectError) {
  let rules = first;
  let version = 4n;
  const asked: SetSiteRulesRequest[] = [];
  const transport = createRouterTransport(({ service }) => {
    service(SiteService, {
      getSiteRules: () => create(GetSiteRulesResponseSchema, { rules, version }),
      setSiteRules: (req) => {
        asked.push(req);
        if (fail) throw fail;
        rules = req.rules ?? rules;
        version++;
        return create(SetSiteRulesResponseSchema, { rules, version });
      },
    });
  });
  return { transport, asked };
}

const some = create(SiteRulesSchema, {
  redirects: [{ from: "/old", to: "/new" }],
  access: [
    { path: "/private", kind: SiteAccessKind.PASSWORD, users: [{ name: "anna" }] },
    { path: "/", kind: SiteAccessKind.NEVER_FROM, networks: ["203.0.113.7"] },
  ],
  headers: [{ name: "X-Powered-By", value: "" }],
  errorPages: { notFound: "/404.html" },
});

it("shows the rules, and lets those who cannot manage change nothing", async () => {
  const { transport } = api(some);
  const { container } = renderWithApi(
    <>
      <SiteRulesPart of="redirects" site={blog} canManage={false} />
      <SiteRulesPart of="visitors" site={blog} canManage={false} />
      <SiteRulesPart of="answers" site={blog} canManage={false} />
    </>,
    transport,
  );
  const paths = await screen.findByRole("list", { name: "Paths of blog that lead elsewhere" });
  expect(paths).toHaveTextContent("/old /new");
  expect(screen.getByRole("list", { name: "Who may come in to blog" })).toHaveTextContent(
    "/privateWith a password: annaThe whole siteNot from 203.0.113.7",
  );
  expect(screen.getByText("X-Powered-By is taken out")).toBeInTheDocument();
  expect(screen.getByLabelText("Not found")).toHaveValue("/404.html");
  expect(screen.queryByRole("button", { name: /Remove|Add|Save|Set|Paste|Make/ })).toBeNull();
  await expectAccessible(container);
});

it("adds paths, one by one and as a list", async () => {
  const { transport, asked } = api(some);
  renderWithApi(<SiteRulesPart of="redirects" site={blog} canManage />, transport);
  fireEvent.click(await screen.findByRole("button", { name: "Add a path" }));
  const form = screen.getByRole("form", { name: "New path" });
  fireEvent.click(within(form).getByRole("button", { name: "Add the path" }));
  expect(within(form).getByText("Enter a path that starts with /.")).toBeInTheDocument();
  expect(asked).toHaveLength(0);
  fireEvent.change(within(form).getByLabelText("Path"), { target: { value: "/shop/*" } });
  fireEvent.change(within(form).getByLabelText("Leads to"), {
    target: { value: "https://shop.example/*" },
  });
  fireEvent.change(within(form).getByLabelText("For how long"), { target: { value: "now" } });
  fireEvent.click(within(form).getByRole("button", { name: "Add the path" }));
  await waitFor(() => expect(screen.queryByRole("form", { name: "New path" })).toBeNull());
  expect(asked[0]?.version).toBe(4n);
  expect(asked[0]?.rules?.redirects.map((r) => [r.from, r.to, r.forNow])).toEqual([
    ["/old", "/new", false],
    ["/shop/*", "https://shop.example/*", true],
  ]);
  // The rest stays as it was.
  expect(asked[0]?.rules?.access).toHaveLength(2);

  fireEvent.click(screen.getByRole("button", { name: "Paste a list" }));
  const list = screen.getByRole("form", { name: "A list of paths" });
  fireEvent.change(within(list).getByLabelText("Paths and where they lead"), {
    target: { value: "/old /newer\nRedirect 301 /a /b" },
  });
  fireEvent.click(within(list).getByRole("button", { name: "Add these" }));
  await waitFor(() => expect(asked).toHaveLength(2));
  expect(asked[1]?.version).toBe(5n);
  expect(asked[1]?.rules?.redirects.map((r) => `${r.from} ${r.to}`)).toEqual([
    "/shop/* https://shop.example/*",
    "/old /newer",
    "/a /b",
  ]);
});

it("asks for a password, and keeps those that there are", async () => {
  const { transport, asked } = api(some);
  const { container } = renderWithApi(
    <SiteRulesPart of="visitors" site={blog} canManage />,
    transport,
  );
  fireEvent.click(await screen.findByRole("button", { name: "Change the rule for /private" }));
  const form = screen.getByRole("form", { name: "Change the rule for /private" });
  expect(within(form).getByLabelText("Path")).toBeDisabled();
  fireEvent.click(within(form).getByRole("button", { name: "Another name" }));
  fireEvent.change(within(form).getByLabelText("Name 2"), { target: { value: "bert" } });
  fireEvent.click(within(form).getByRole("button", { name: "Save" }));
  expect(within(form).getByRole("alert")).toHaveTextContent("Each new name needs a password.");
  await expectAccessible(container);
  fireEvent.change(within(form).getByLabelText("Password 2"), { target: { value: "battery st" } });
  fireEvent.click(within(form).getByRole("button", { name: "Save" }));
  await waitFor(() => expect(asked).toHaveLength(1));
  expect(asked[0]?.rules?.access[0]?.users.map((u) => [u.name, u.password])).toEqual([
    ["anna", ""],
    ["bert", "battery st"],
  ]);
  expect(asked[0]?.rules?.access[1]?.kind).toBe(SiteAccessKind.NEVER_FROM);
});

it("adds a rule for addresses", async () => {
  const { transport, asked } = api(create(SiteRulesSchema));
  renderWithApi(<SiteRulesPart of="visitors" site={blog} canManage />, transport);
  fireEvent.click(await screen.findByRole("button", { name: "Add a rule" }));
  const form = screen.getByRole("form", { name: "New rule" });
  fireEvent.change(within(form).getByLabelText("Path"), { target: { value: "/admin" } });
  fireEvent.change(within(form).getByLabelText("Who may come in"), {
    target: { value: String(SiteAccessKind.ONLY_FROM) },
  });
  fireEvent.click(within(form).getByRole("button", { name: "Add the rule" }));
  expect(within(form).getByRole("alert")).toHaveTextContent("Enter at least one address.");
  fireEvent.change(within(form).getByLabelText("Addresses"), {
    target: { value: "203.0.113.7, 2001:db8::/32" },
  });
  fireEvent.click(within(form).getByRole("button", { name: "Add the rule" }));
  await waitFor(() => expect(asked).toHaveLength(1));
  expect(asked[0]?.rules?.access[0]).toMatchObject({
    path: "/admin",
    kind: SiteAccessKind.ONLY_FROM,
    users: [],
    networks: ["203.0.113.7", "2001:db8::/32"],
  });
});

it("sets headers and pages, and shows why the server refuses", async () => {
  const ok = api(create(SiteRulesSchema));
  const { unmount } = renderWithApi(
    <SiteRulesPart of="answers" site={blog} canManage />,
    ok.transport,
  );
  fireEvent.click(await screen.findByRole("button", { name: "Make browsers more careful" }));
  await waitFor(() => expect(ok.asked).toHaveLength(1));
  expect(ok.asked[0]?.rules?.headers.map((h) => h.name)).toContain("X-Content-Type-Options");
  fireEvent.change(screen.getByLabelText("Does not answer"), { target: { value: "/away.html " } });
  fireEvent.click(screen.getByRole("button", { name: "Save the pages" }));
  expect(await screen.findByText("Saved.")).toBeInTheDocument();
  expect(ok.asked[1]?.rules?.errorPages?.broken).toBe("/away.html");
  unmount();

  const no = api(
    some,
    new ConnectError("the header Set-Cookie belongs to the server", Code.InvalidArgument),
  );
  renderWithApi(<SiteRulesPart of="answers" site={blog} canManage />, no.transport);
  fireEvent.change(await screen.findByLabelText("Header"), { target: { value: "Set-Cookie" } });
  fireEvent.click(screen.getByRole("button", { name: "Set the header" }));
  expect(await screen.findByText(/belongs to the server/)).toBeInTheDocument();
  expect(screen.getByLabelText("Header")).toHaveValue("Set-Cookie");
});
