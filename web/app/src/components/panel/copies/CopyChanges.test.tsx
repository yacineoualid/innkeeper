// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  SiteKind,
  SiteSchema,
  SiteState,
  WordPressChangeKind,
  WordPressChangeState,
  WordPressService,
} from "@innkeeper/api";
import { fireEvent, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { expectAccessible, renderWithApi } from "../../test-utils.tsx";
import { CopyChanges } from "./CopyChanges.tsx";

const copy = (ofSiteId = "s1") =>
  create(SiteSchema, {
    id: "s2",
    projectId: "p1",
    name: "shop-copy",
    kind: SiteKind.PHP,
    state: SiteState.READY,
    locked: true,
    copy: {
      ofSiteId,
      ofSiteName: "shop",
      madeAt: timestampFromDate(new Date("2026-12-29T10:00:00Z")),
    },
  });

/** A server that compares, and notes what it was to bring. */
function server(changes: object[], fails = 0) {
  const asked: unknown[] = [];
  let left = fails;
  const transport = createRouterTransport(({ service }) => {
    service(WordPressService, {
      compareWordPressCopy: () => {
        if (left-- > 0) throw new ConnectError("The copy is broken.", Code.FailedPrecondition);
        return { changes, since: { orders: 3 } };
      },
      bringWordPressCopy: (r) => {
        asked.push([r.siteId, r.changeIds, r.overwriteIds]);
        throw new ConnectError("Meanwhile, somebody has changed this.", Code.FailedPrecondition);
      },
    });
  });
  return { transport, asked };
}

const both = [
  {
    id: "look",
    kind: WordPressChangeKind.LOOK,
    state: WordPressChangeState.CHANGED,
    count: 1,
    names: ["blogname"],
  },
  {
    id: "post:7",
    kind: WordPressChangeKind.POST,
    type: "page",
    title: "Home",
    state: WordPressChangeState.CHANGED,
    liveChanged: true,
  },
];

describe("CopyChanges", () => {
  it("asks before it brings something, and says why it could not", async () => {
    const { transport, asked } = server(both);
    renderWithApi(<CopyChanges site={copy()} canManage />, transport);
    expect(await screen.findByText(/shop has got 3 orders/)).toBeVisible();
    await expectAccessible();
    fireEvent.click(screen.getByRole("checkbox", { name: "Home (page)" }));
    fireEvent.click(screen.getByRole("button", { name: "Bring 2 things to shop" }));
    expect(await screen.findByRole("dialog")).toHaveTextContent("is lost: Home (page)");
    fireEvent.click(screen.getByRole("button", { name: "Bring them" }));
    expect(await screen.findByText("Meanwhile, somebody has changed this.")).toBeVisible();
    expect(asked).toEqual([["s2", ["look", "post:7"], ["post:7"]]]);
  });

  it("only shows it to whoever may not change anything", async () => {
    renderWithApi(<CopyChanges site={copy()} canManage={false} />, server(both).transport);
    expect(await screen.findByRole("checkbox", { name: "Home (page)" })).toBeDisabled();
    expect(screen.queryByRole("button", { name: /^Bring/ })).toBeNull();
  });

  it("says that nothing was changed, and why it could not look", async () => {
    const { unmount } = renderWithApi(
      <CopyChanges site={copy()} canManage />,
      server([]).transport,
    );
    expect(await screen.findByText("Nothing was changed in the copy yet")).toBeVisible();
    unmount();
    renderWithApi(<CopyChanges site={copy()} canManage />, server([], 1).transport);
    expect(await screen.findByText("The copy is broken.")).toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: "Look again" }));
    expect(await screen.findByText("Nothing was changed in the copy yet")).toBeVisible();
  });

  it("knows that the live site is gone", async () => {
    renderWithApi(<CopyChanges site={copy("")} canManage />, server(both).transport);
    expect(await screen.findByText(/shop is gone/)).toBeVisible();
  });
});
