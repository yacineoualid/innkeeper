// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  AcceptedFileSchema,
  FileCheckService,
  FoundFileKind,
  FoundFileSchema,
  FoundFileSign,
  type GetFileCheckResponse,
  GetFileCheckResponseSchema,
  ListFilesAsideResponseSchema,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, it } from "vitest";
import { describeFound } from "../../lib/filechecks.ts";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { FileCheckCard } from "./FileCheck.tsx";

const at = timestampFromDate(new Date("2026-12-26T03:00:00Z"));

function api(first: GetFileCheckResponse, refuse?: string) {
  let check = first;
  const asked: string[] = [];
  const aside: { id: string; path: string }[] = [];
  const without = (path: string) => {
    if (refuse) throw new ConnectError(refuse, Code.InvalidArgument);
    check = create(GetFileCheckResponseSchema, {
      ...check,
      found: check.found.filter((f) => f.path !== path),
    });
  };
  const transport = createRouterTransport(({ service }) => {
    service(FileCheckService, {
      getFileCheck: () => check,
      startFileCheck: () => {
        asked.push("look");
        check = create(GetFileCheckResponseSchema, { ...check, running: true });
        return {};
      },
      setFileAside: (r) => {
        asked.push(`aside ${r.path} ${r.sha256}`);
        without(r.path);
        aside.push({ id: "f1", path: r.path });
        return {};
      },
      putOriginalBack: (r) => {
        asked.push(`original ${r.path} ${r.sha256}`);
        without(r.path);
        return {};
      },
      acceptFile: (r) => {
        asked.push(`accept ${r.path} ${r.sha256}`);
        without(r.path);
        check = create(GetFileCheckResponseSchema, {
          ...check,
          accepted: [create(AcceptedFileSchema, { path: r.path, sha256: r.sha256, at, by: "Ada" })],
        });
        return {};
      },
      unacceptFile: (r) => {
        asked.push(`unaccept ${r.path}`);
        check = create(GetFileCheckResponseSchema, { ...check, accepted: [] });
        return {};
      },
      listFilesAside: () =>
        create(ListFilesAsideResponseSchema, {
          files: aside.map((f) => ({ ...f, sizeBytes: 30n, at, deletedAt: at })),
        }),
      putFileBack: (r) => {
        asked.push(`back ${r.fileId}`);
        aside.length = 0;
        return { path: "x" };
      },
    });
  });
  return { transport, asked };
}

const bad = "sites/shop/public/wp-content/uploads/x.php";
const changed = "sites/shop/public/index.php";
const found = create(GetFileCheckResponseSchema, {
  lookedAt: at,
  files: 1234n,
  found: [
    {
      path: bad,
      kind: FoundFileKind.OUT_OF_PLACE,
      signs: [FoundFileSign.RUNS_REQUEST, FoundFileSign.RUNS_HIDDEN],
      sha256: "1",
      sizeBytes: 30n,
      changedAt: at,
    },
    {
      path: changed,
      kind: FoundFileKind.CHANGED,
      of: "WordPress 7.1",
      sha256: "2",
      sizeBytes: 400n,
      changedAt: at,
      original: true,
    },
  ],
  unknown: ["Sold 3"],
});

const show = (a: ReturnType<typeof api>, canManage = true) =>
  renderWithApi(
    <FileCheckCard projectId="p1" projectName="shop" canManage={canManage} />,
    a.transport,
  );

it("shows what was found, and what to do", async () => {
  const a = api(found);
  const { container } = show(a);
  const list = await screen.findByRole("list", { name: "Files found in shop" });
  const files = within(list).getAllByRole("listitem");
  expect(files[0]).toHaveTextContent(
    "It is a program among the uploads, where only pictures and documents belong. It runs whatever a visitor sends and it runs code that is hidden in it.",
  );
  expect(files[0]).toHaveTextContent("Looks harmful");
  expect(files[1]).toHaveTextContent("It is not as the makers of WordPress 7.1 published it.");
  expect(files[1]).toHaveTextContent("Look at it");
  expect(screen.getByText("Somebody may have broken in")).toBeVisible();
  expect(screen.getByText(/The server looked through 1,234 files on/)).toBeVisible();
  expect(screen.getByText(/Nobody could compare Sold 3/)).toBeVisible();
  await expectAccessible(container);
});

it("sets a file aside, and puts it back when asked twice", async () => {
  const a = api(found);
  show(a);
  fireEvent.click(await screen.findByRole("button", { name: `Set ${bad} aside` }));
  const kept = await screen.findByRole("list", { name: "Files of shop set aside" });
  expect(kept).toHaveTextContent(bad);
  expect(a.asked).toEqual([`aside ${bad} 1`]);
  expect(screen.queryByText("Somebody may have broken in")).not.toBeInTheDocument();
  fireEvent.click(within(kept).getByRole("button", { name: `Put ${bad} back` }));
  expect(a.asked).toHaveLength(1);
  fireEvent.click(await screen.findByRole("button", { name: "Put the file back" }));
  await waitFor(() => expect(a.asked).toEqual([`aside ${bad} 1`, "back f1"]));
  await waitFor(() =>
    expect(screen.queryByRole("list", { name: "Files of shop set aside" })).not.toBeInTheDocument(),
  );
});

it("puts an original back, and takes a file off the list that belongs there", async () => {
  const a = api(found);
  show(a);
  fireEvent.click(
    await screen.findByRole("button", { name: `Put the original of ${changed} back` }),
  );
  expect(await screen.findByText(/The original of WordPress 7.1 is back/)).toBeVisible();
  fireEvent.click(screen.getByRole("button", { name: `${bad} belongs here` }));
  const belong = await screen.findByRole("list", { name: "Files that belong in shop" });
  expect(belong).toHaveTextContent("Ada said so on");
  expect(screen.getByText("Nothing was found.")).toBeVisible();
  fireEvent.click(within(belong).getByRole("button", { name: `Put ${bad} on the list again` }));
  await waitFor(() =>
    expect(a.asked).toEqual([`original ${changed} 2`, `accept ${bad} 1`, `unaccept ${bad}`]),
  );
});

it("says why something did not work", async () => {
  show(api(found, "this file changed since it was found: look again"));
  fireEvent.click(await screen.findByRole("button", { name: `Set ${bad} aside` }));
  expect(await screen.findByText(/changed since it was found/)).toBeVisible();
});

it("looks now", async () => {
  const a = api(create(GetFileCheckResponseSchema));
  show(a);
  expect(await screen.findByText("The server has not looked yet.")).toBeVisible();
  fireEvent.click(screen.getByRole("button", { name: "Look now" }));
  expect(await screen.findByText("Looking through the files…")).toBeVisible();
  expect(a.asked).toEqual(["look"]);
});

it("lets those who may only read do nothing", async () => {
  show(api(found), false);
  await screen.findByRole("list", { name: "Files found in shop" });
  expect(screen.queryByRole("button")).not.toBeInTheDocument();
});

it("describes files of each kind", () => {
  const say = (init: Parameters<typeof create<typeof FoundFileSchema>>[1]) =>
    describeFound(create(FoundFileSchema, init));
  expect(say({ kind: FoundFileKind.HARMFUL, signs: [FoundFileSign.CODE_IN_PICTURE] })).toBe(
    "It calls itself a picture, and has a program in it.",
  );
  expect(say({ kind: FoundFileKind.ADDED, of: "Akismet 5" })).toBe(
    "It is a program among the files of Akismet 5, whose makers did not put it there.",
  );
  expect(say({ kind: FoundFileKind.VIRUS, virus: "Win.Trojan.X" })).toBe(
    "ClamAV knows it as Win.Trojan.X.",
  );
  expect(
    say({
      kind: FoundFileKind.HARMFUL,
      signs: [FoundFileSign.RUNS_REQUEST, FoundFileSign.HIDES_NAMES, FoundFileSign.KNOWN_SHELL],
    }),
  ).toBe(
    "It runs whatever a visitor sends, it hides which functions it calls and it has the name of a well-known back door in it.",
  );
});
