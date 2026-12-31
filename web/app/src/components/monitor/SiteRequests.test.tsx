// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { durationFromMs, timestampFromMs } from "@bufbuild/protobuf/wkt";
import { createRouterTransport } from "@connectrpc/connect";
import {
  type GetSiteTrafficRequest,
  GetSiteTrafficResponseSchema,
  ListSiteTrafficResponseSchema,
  MonitorService,
  type SetSiteWatchedRequest,
  SiteTrafficSchema,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { formatFailed, formatMilliseconds, formatRate, formatTypical } from "../../lib/monitor.ts";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { SiteRequests } from "./SiteRequests.tsx";
import { SiteWatch } from "./SiteWatch.tsx";

const until = Date.UTC(2026, 11, 24, 12, 0);
const minute = 60_000;

const points = (_: GetSiteTrafficRequest) =>
  create(GetSiteTrafficResponseSchema, {
    window: {
      from: timestampFromMs(until - 24 * 60 * minute),
      until: timestampFromMs(until),
      step: durationFromMs(5 * minute),
    },
    points: [
      {
        at: timestampFromMs(until - 10 * minute),
        answered: 100,
        redirected: 20,
        refused: 3,
        failed: 0.5,
        sent: 2048n,
        typicalTime: durationFromMs(35),
        slowTime: durationFromMs(1200),
      },
      { at: timestampFromMs(until - 5 * minute) },
    ],
  });

function serve(names: string[], answer = points) {
  return createRouterTransport(({ service }) => {
    service(MonitorService, {
      listSiteTraffic: () =>
        create(ListSiteTrafficResponseSchema, {
          sites: names.map((name, i) => ({
            siteId: name,
            name,
            requests: BigInt(i * 2000),
            failed: BigInt(i * 5),
            typicalTime: i > 0 ? durationFromMs(135) : undefined,
            watched: i > 0,
            health:
              i > 0 ? { checkedAt: timestampFromMs(until), problem: "it answered 500" } : undefined,
          })),
        }),
      getSiteTraffic: answer,
    });
  });
}

describe("SiteRequests", () => {
  it("shows the share of the page cache once a site has one", async () => {
    const transport = createRouterTransport(({ service }) => {
      service(MonitorService, {
        listSiteTraffic: () =>
          create(ListSiteTrafficResponseSchema, {
            sites: [
              { siteId: "a", name: "blog", requests: 2000n, fromCache: 1900n },
              { siteId: "b", name: "shop", requests: 10n },
            ],
          }),
        getSiteTraffic: (r) => {
          const out = points(r);
          for (const p of out.points) p.fromCache = 90;
          return out;
        },
      });
    });
    renderWithApi(<SiteRequests projectId="p1" siteId="a" />, transport);
    expect(await screen.findByLabelText("Together")).toHaveTextContent(
      "Requests2,000Failed0Typical time–From the cache95%",
    );
    expect(
      await screen.findByRole("heading", { name: "blog: from the page cache" }),
    ).toBeInTheDocument();
  });

  it("shows one site, with every moment to read", async () => {
    const answer = vi.fn(points);
    const { container } = renderWithApi(
      <SiteRequests projectId="p1" siteId="shop" />,
      serve(["blog", "shop"], answer),
    );
    expect(await screen.findByLabelText("Together")).toHaveTextContent(
      "Requests2,000Failed5 (0.3%)Typical time135 ms",
    );
    expect(await screen.findByRole("region", { name: "Requests to shop" })).toBeVisible();
    const slider = screen.getByRole("slider", { name: /^shop: requests a minute/ });
    fireEvent.change(slider, { target: { value: "0" } });
    expect(slider.getAttribute("aria-valuetext")).toMatch(
      /Answered 120, Not found or refused 3, Failed 0.5$/,
    );
    await expectAccessible(container);
    expect(answer.mock.calls.map(([r]) => r.siteId)).toEqual(["shop"]);
  });
});

describe("SiteWatch", () => {
  it("turns the checks of a site off, and says what the last one found", async () => {
    const set = vi.fn((_: SetSiteWatchedRequest) => ({}));
    const transport = createRouterTransport(({ service }) => {
      service(MonitorService, { setSiteWatched: set });
    });
    const shop = create(SiteTrafficSchema, {
      siteId: "s1",
      name: "shop",
      watched: true,
      health: { checkedAt: timestampFromMs(until), problem: "it answered 500" },
    });
    renderWithApi(<SiteWatch site={shop} canManage />, transport);
    const toggle = await screen.findByRole("switch", { name: "Check that shop answers" });
    expect(toggle).toBeChecked();
    expect(screen.getByText(/: It answered 500\.$/)).toBeVisible();
    fireEvent.click(toggle);
    await waitFor(() => expect(set).toHaveBeenCalled());
    expect(set.mock.calls[0]?.[0]).toMatchObject({ siteId: "s1", watched: false });
  });
});

describe("the numbers", () => {
  it("are written for people", () => {
    expect(formatRate(0.44)).toBe("0.4");
    expect(formatRate(1234.5)).toBe("1,235");
    expect(formatMilliseconds(999.6)).toBe("1 s");
    expect(formatMilliseconds(2500)).toBe("2.5 s");
    expect(formatFailed(1n, 100_000n)).toBe("1 (under 0.1%)");
    expect(formatFailed(0n, 0n)).toBe("0");
    expect(formatTypical(25)).toBe("under 50 ms");
    expect(formatTypical(135)).toBe("135 ms");
    expect(formatTypical(undefined)).toBe("–");
  });
});
