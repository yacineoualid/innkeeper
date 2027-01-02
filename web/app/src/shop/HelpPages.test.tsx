// SPDX-License-Identifier: AGPL-3.0-only

import { timestampFromMs } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createClient, createRouterTransport } from "@connectrpc/connect";
import { HelpPageService, NewsService, PageSubject, ShopService } from "@innkeeper/api";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { expectAccessible } from "../components/test-utils.tsx";
import { ShopApp } from "./ShopApp.tsx";

const phone = {
  slug: "mail-on-a-phone",
  language: "en",
  subject: PageSubject.EMAIL,
  title: "Mail on a phone",
  begins: "Take the address.",
};
const slow = { ...phone, slug: "slow", subject: PageSubject.SITES, title: "A slow website" };

function shop(path: string, { open = false, search = "?language=en" } = {}) {
  const calls = { lists: [] as [string, string][], said: [] as [string, string, boolean][] };
  const transport = createRouterTransport(({ service }) => {
    service(ShopService, {
      readShopfront: () => ({
        host: "Ada Hosting",
        open,
        foot: { host: "Ada Hosting", helpPages: true, statusUrl },
        language: "en",
      }),
    });
    service(HelpPageService, {
      listHelpPages: (r) => {
        calls.lists.push([r.language, r.text]);
        if (r.text === "zebra") return { pages: [] };
        if (r.text) return { pages: [phone] };
        return { pages: [slow, { ...phone, customersOnly: true }] };
      },
      readHelpPage: (r) => {
        if (r.slug !== phone.slug) throw new ConnectError("there is no such page", Code.NotFound);
        return {
          page: phone,
          text: "Intro with [a link](/store/help/slow).\n\n## Then\n\n- **One**\n\n```\ncode\n```",
          changedAt: timestampFromMs(Date.UTC(2027, 0, 5, 12)),
        };
      },
      sayWhetherItHelped: (r) => {
        calls.said.push([r.slug, r.language, r.helped]);
        throw new ConnectError("not counted", Code.Unavailable);
      },
    });
  });
  const { container } = render(
    <ShopApp
      path={path}
      search={search}
      client={createClient(ShopService, transport)}
      help={createClient(HelpPageService, transport)}
      news={createClient(NewsService, transport)}
    />,
  );
  return { calls, container };
}

const statusUrl = "https://status.example.com/index.html";

describe("help pages", () => {
  it("are there by subject also if the shop is closed, and are found by words", async () => {
    const { calls, container } = shop("/store/help");
    const sites = await screen.findByRole("list", { name: "Websites" });
    expect(within(sites).getByRole("link", { name: "A slow website" })).toHaveAttribute(
      "href",
      "/store/help/slow?language=en",
    );
    expect(screen.getByRole("list", { name: "Email" })).toHaveTextContent(
      "Mail on a phoneFor customersTake the address.",
    );
    expect(screen.queryByRole("heading", { name: "Bills and contracts" })).toBeNull();
    expect(screen.queryByText("This shop is closed")).toBeNull();
    expect(screen.getByRole("link", { name: "Status" })).toHaveAttribute("href", statusUrl);
    expect(document.title).toBe("Help – Ada Hosting");
    await expectAccessible(container);

    const words = screen.getByLabelText("What are you looking for?");
    fireEvent.change(words, { target: { value: " my phone " } });
    fireEvent.click(screen.getByRole("button", { name: "Look" }));
    // Until the answer is there, nobody takes all pages for those that were found.
    expect(screen.queryByText(/pages for “my phone”/)).toBeNull();
    expect(await screen.findByText("One page for “my phone”")).toBeVisible();
    expect(screen.queryByRole("list", { name: "Websites" })).toBeNull();
    fireEvent.change(words, { target: { value: "zebra" } });
    fireEvent.click(screen.getByRole("button", { name: "Look" }));
    expect(await screen.findByText(/^There is nothing for “zebra”/)).toBeVisible();
    fireEvent.change(words, { target: { value: "" } });
    expect(await screen.findByRole("list", { name: "Websites" })).toBeVisible();
    expect(calls.lists.map(([, t]) => t)).toEqual(["", "my phone", "zebra", ""]);
  });

  it("show a page, and ask whether it helped", async () => {
    const { calls, container } = shop("/store/help/mail-on-a-phone");
    expect(await screen.findByRole("heading", { level: 1, name: "Mail on a phone" })).toBeVisible();
    expect(screen.getByRole("heading", { level: 2, name: "Then" })).toBeVisible();
    expect(screen.getByRole("link", { name: "a link" })).toHaveAttribute(
      "href",
      "/store/help/slow?language=en",
    );
    expect(screen.queryByRole("button", { name: "Copy" })).toBeNull();
    expect(screen.getByText("Last changed on January 5, 2027")).toBeVisible();
    await expectAccessible(container);
    fireEvent.click(screen.getByRole("button", { name: "No" }));
    expect(screen.getByRole("status")).toHaveTextContent("We count that, and not who said so.");
    expect(screen.getByRole("link", { name: "Ask us" })).toHaveAttribute("href", "/panel/help");
    await waitFor(() => expect(calls.said).toEqual([["mail-on-a-phone", "en", false]]));
  });

  it("say that a page is there in another language only", async () => {
    const { container } = shop("/store/help/mail-on-a-phone", { search: "?language=de" });
    expect(await screen.findByText("Diese Seite gibt es nur in dieser Sprache.")).toBeVisible();
    expect(container.querySelector("article")).toHaveAttribute("lang", "en");
    fireEvent.click(screen.getByRole("button", { name: "Ja" }));
    expect(screen.queryByRole("link", { name: "Fragen Sie uns" })).toBeNull();
  });

  it("say that a page is not there, and lead to the others", async () => {
    shop("/store/help/none");
    expect(await screen.findByText("There is nothing at this address")).toBeVisible();
    expect(screen.getByRole("link", { name: "All help pages" })).toHaveAttribute(
      "href",
      "/store/help?language=en",
    );
  });

  it("stand at the top of the shop", async () => {
    shop("/store", { open: true });
    expect(await screen.findByRole("link", { name: "Help" })).toHaveAttribute(
      "href",
      "/store/help?language=en",
    );
  });
});
