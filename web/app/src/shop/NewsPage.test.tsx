// SPDX-License-Identifier: AGPL-3.0-only

import { timestampFromMs } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError } from "@connectrpc/connect";
import type { ListNewsResponse } from "@innkeeper/api";
import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { expectAccessible } from "../components/test-utils.tsx";
import type { HelpClient } from "./HelpPages.tsx";
import type { NewsClient } from "./NewsPage.tsx";
import { ShopApp, type ShopClient } from "./ShopApp.tsx";

const shop = (news: NewsClient["listNews"], path = "/store/news", host = "Ada Hosting") =>
  render(
    <ShopApp
      path={path}
      search="?language=de"
      client={
        {
          readShopfront: async () => ({ host, open: false, foot: { host, news: true, texts: [] } }),
        } as unknown as ShopClient
      }
      help={{} as HelpClient}
      news={{ listNews: news }}
    />,
  );

describe("news in the shop", () => {
  it("is there for everybody, also as a feed", async () => {
    const asked: string[] = [];
    const { container, unmount } = shop(async (r) => {
      asked.push(r.language ?? "");
      const news = {
        id: "a",
        title: "PHP 8.5",
        text: "Es ist **da**.",
        language: "de",
        shownFrom: timestampFromMs(Date.UTC(2027, 0, 5, 12)),
      };
      return { news: [news] } as unknown as ListNewsResponse;
    });
    expect(await screen.findByRole("heading", { level: 2, name: "PHP 8.5" })).toBeVisible();
    expect(screen.getByRole("heading", { level: 1, name: "Neuigkeiten" })).toBeVisible();
    expect(screen.getByText("5. Januar 2027")).toBeVisible();
    expect(asked).toEqual(["de"]);
    const feed = "/store/news.xml?language=de";
    expect(screen.getByRole("link", { name: "Als Feed (Atom)" })).toHaveAttribute("href", feed);
    expect(document.head.querySelector("link[rel=alternate]")).toHaveAttribute("href", feed);
    expect(await screen.findByRole("link", { name: "Neuigkeiten" })).toHaveAttribute(
      "href",
      "/store/news?language=de",
    );
    await expectAccessible(container);
    unmount();
    expect(document.head.querySelector("link[rel=alternate]")).toBeNull();
  });

  it("says that there is none, or that it did not come", async () => {
    const { unmount } = shop(async () => ({ news: [] }) as unknown as ListNewsResponse);
    expect(await screen.findByText("Es gibt nichts Neues.")).toBeVisible();
    unmount();
    shop(async () => {
      throw new ConnectError("the database is away", Code.Unavailable);
    });
    expect(await screen.findByText("The database is away.")).toBeVisible();
  });

  it("has a way to the beginning also if the host has not said who they are", async () => {
    shop(async () => ({ news: [] }) as unknown as ListNewsResponse, "/store/news", "");
    expect(await screen.findByRole("link", { name: new RegExp(location.host) })).toHaveAttribute(
      "href",
      expect.stringMatching(/^\/store\?/),
    );
  });
});
