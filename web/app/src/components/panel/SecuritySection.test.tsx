// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  AcceptedFileSchema,
  AccountSchema,
  type Advice,
  AdviceGrade,
  AdviceSchema,
  AdviceService,
  BackupPlaceSchema,
  BackupSchema,
  BackupService,
  BackupState,
  DomainSchema,
  FakesAdvice,
  FileCheckService,
  FoundFileKind,
  FoundFileSchema,
  FoundFileSign,
  type GetFileCheckResponse,
  GetFileCheckResponseSchema,
  GuardService,
  ListFilesAsideResponseSchema,
  MailService,
  PutAwaySchema,
  type Site,
  SiteFilterMode,
  SiteKind,
  SiteSchema,
  SiteService,
  SiteState,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, it } from "vitest";
import { describeFound } from "../../lib/filechecks.ts";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { SecuritySection } from "./SecuritySection.tsx";

const at = timestampFromDate(new Date("2026-12-26T03:00:00Z"));

const inDays = (n: number) => timestampFromDate(new Date(Date.now() + n * 86_400_000));

const site = (name: string, more: MessageInitShape<typeof SiteSchema> = {}) =>
  create(SiteSchema, {
    id: name,
    projectId: "p1",
    name,
    kind: SiteKind.PHP,
    phpVersion: "8.4",
    state: SiteState.READY,
    wordpress: true,
    domains: [create(DomainSchema, { name: `${name}.example`, certificateNotAfter: inDays(60) })],
    ...more,
  });

function api(
  first: GetFileCheckResponse,
  {
    refuse,
    advice = [],
    sites = [],
    fakes = FakesAdvice.DONE,
    modes = {},
    limited = true,
  }: {
    /** What the server says to whoever sets a file aside. */
    refuse?: string;
    advice?: Advice[];
    sites?: Site[];
    fakes?: FakesAdvice;
    modes?: Record<string, SiteFilterMode>;
    limited?: boolean;
  } = {},
) {
  let check = first;
  let list = advice;
  let slow = limited;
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
    service(AdviceService, {
      listProjectAdvice: () => ({ advice: list }),
      putProjectAdviceAway: (r) => {
        asked.push(`away ${r.adviceId} ${r.reason}`);
        list = list.map((a) => ({
          ...a,
          putAway: create(PutAwaySchema, { by: "Ada", reason: r.reason, at }),
        }));
        return {};
      },
      takeProjectAdviceBack: (r) => {
        asked.push(`on the list ${r.adviceId}`);
        list = list.map((a) => ({ ...a, putAway: undefined }));
        return {};
      },
    });
    service(SiteService, {
      listSites: () => ({ sites }),
      listPhpVersions: () => ({
        versions: [
          {
            version: "8.4",
            securitySupported: true,
            securitySupportUntil: timestampFromDate(new Date("2028-12-31T12:00:00Z")),
          },
        ],
      }),
      getSiteRules: (r) => ({
        rules: { filter: { mode: modes[r.siteId] ?? SiteFilterMode.UNSPECIFIED } },
        version: 3n,
      }),
      setSiteRules: (r) => {
        modes[r.siteId] = r.rules?.filter?.mode ?? SiteFilterMode.UNSPECIFIED;
        asked.push(`rules ${r.siteId} ${SiteFilterMode[modes[r.siteId] ?? 0]} ${r.version}`);
        return {};
      },
      listSiteAttacks: () => ({
        attacks: [
          { path: "/a", times: 96 },
          { path: "/b", times: 32 },
        ],
      }),
    });
    service(GuardService, {
      getSiteSignIns: () => ({ applies: true, limited: slow }),
      setSiteSignIns: (r) => {
        slow = r.limited;
        asked.push(`sign-ins ${r.siteId} ${r.limited}`);
        return {};
      },
    });
    service(BackupService, {
      listBackups: () => ({
        backups: [
          create(BackupSchema, {
            id: "b1",
            state: BackupState.SUCCEEDED,
            startedAt: inDays(-0.4),
            endedAt: inDays(-0.4),
          }),
        ],
        place: create(BackupPlaceSchema),
      }),
    });
    service(MailService, {
      listMail: () => ({ domains: [{ id: "d1", name: "shop.example" }] }),
      getMailReports: () => ({ advice: fakes }),
    });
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

const project = create(AccountSchema, { id: "p1", name: "shop" });
const show = (a: ReturnType<typeof api>, canManage = true) =>
  renderWithApi(<SecuritySection project={project} canManage={canManage} />, a.transport);

const clean = create(GetFileCheckResponseSchema, { lookedAt: at, files: 1234n });

it("has what looks harmful on the lamp, and says what to do then", async () => {
  const { container } = show(api(found));
  const lamp = await screen.findByRole("region", { name: "Needs you" });
  expect(
    within(lamp).getByRole("heading", { name: "A file in shop does not belong there" }),
  ).toBeVisible();
  const [file, ...others] = within(
    within(lamp).getByRole("list", { name: "Files found in shop" }),
  ).getAllByRole("listitem");
  expect(others).toEqual([]);
  expect(file).toHaveTextContent(
    "It is a program among the uploads, where only pictures and documents belong. It runs whatever a visitor sends and it runs code that is hidden in it.",
  );
  expect(screen.getByRole("heading", { name: "What to do then" })).toBeVisible();
  expect(screen.getByText(/when the first of them came/)).toHaveTextContent(/26/);
  // Nobody says that all is well meanwhile, and what may be on purpose is only on the list.
  expect(screen.queryByRole("region", { name: "How it is" })).toBeNull();
  const looked = screen.getByRole("list", { name: "What we looked at" });
  expect(looked).toHaveTextContent("A file is not as its makers published it");
  expect(looked).not.toHaveTextContent("Harmful files");
  await expectAccessible(container);
});

it("sets a file aside, and puts it back when asked twice", async () => {
  const a = api(found);
  show(a);
  fireEvent.click(await screen.findByRole("button", { name: `Set aside: ${bad}` }));
  // What closes the hole stays there.
  expect(await screen.findByRole("heading", { name: /Now close the hole$/ })).toBeVisible();
  expect(screen.getByRole("heading", { name: "What to do then" })).toBeVisible();
  expect(a.asked).toEqual([`aside ${bad} 1`]);
  fireEvent.click(screen.getByRole("button", { name: /^Files that are set aside/ }));
  const kept = screen.getByRole("list", { name: "Files of shop set aside" });
  expect(kept).toHaveTextContent(bad);
  fireEvent.click(within(kept).getByRole("button", { name: `Put back: ${bad}` }));
  expect(a.asked).toHaveLength(1);
  fireEvent.click(await screen.findByRole("button", { name: "Put the file back" }));
  await waitFor(() => expect(a.asked).toEqual([`aside ${bad} 1`, "back f1"]));
  await waitFor(() =>
    expect(screen.queryByRole("button", { name: /^Files that are set aside/ })).toBeNull(),
  );
});

it("sets all aside at once, and puts the original in the place where there is one", async () => {
  const both = create(GetFileCheckResponseSchema, {
    ...found,
    found: found.found.map((f) => ({ ...f, signs: [FoundFileSign.RUNS_HIDDEN] })),
  });
  const a = api(both);
  show(a);
  expect(await screen.findByText(/Where there is an original, it takes their place/)).toBeVisible();
  fireEvent.click(screen.getByRole("button", { name: "Set both aside" }));
  expect(await screen.findByText(/^They are set aside/)).toBeVisible();
  expect(a.asked).toEqual([`aside ${bad} 1`, `original ${changed} 2`]);
});

it("puts an original back, and takes a file off the list that belongs there", async () => {
  const a = api(found);
  show(a);
  fireEvent.click(await screen.findByRole("button", { name: /^More: A file is not/ }));
  const side = await screen.findByRole("dialog");
  fireEvent.click(within(side).getByRole("button", { name: `Put the original back: ${changed}` }));
  expect(await screen.findByText(/The original of WordPress 7.1 is back/)).toBeInTheDocument();
  // There is no other one, so the side is gone.
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  fireEvent.click(screen.getByRole("button", { name: `It belongs here: ${bad}` }));
  fireEvent.click(await screen.findByRole("button", { name: /^Files that belong here/ }));
  const belong = screen.getByRole("list", { name: "Files that belong in shop" });
  expect(belong).toHaveTextContent("Ada said so on");
  expect(screen.getByText(/^None in 1,234 files/)).toBeVisible();
  fireEvent.click(within(belong).getByRole("button", { name: `On the list again: ${bad}` }));
  await waitFor(() =>
    expect(a.asked).toEqual([`original ${changed} 2`, `accept ${bad} 1`, `unaccept ${bad}`]),
  );
});

it("says why something did not work", async () => {
  show(api(found, { refuse: "this file changed since it was found: look again" }));
  fireEvent.click(await screen.findByRole("button", { name: `Set aside: ${bad}` }));
  expect(await screen.findByText(/changed since it was found/)).toBeVisible();
});

it("looks again now", async () => {
  const a = api(create(GetFileCheckResponseSchema));
  show(a);
  expect(await screen.findByText(/^Nobody has looked yet/)).toBeVisible();
  fireEvent.click(screen.getByRole("button", { name: "Look again now" }));
  expect(await screen.findByText("Looking through the files…")).toBeVisible();
  expect(a.asked).toEqual(["look"]);
});

const updates = create(AdviceSchema, {
  id: "wordpress-updates:p1:1",
  grade: AdviceGrade.SOON,
  title: "The WordPress of shop has updates",
  why: "Most sites fall to a hole for which there was an update.",
  what: "Install them.",
  link: "/panel/projects/p1/sites/shop",
  projectId: "p1",
  details: ["Tulip 1.9 → 1.10", "Bulbs 2 → 3", "Pots 4 → 5"],
});

it("says of all that was looked at how it is", async () => {
  const { container } = show(api(clean, { sites: [site("shop"), site("journal")] }));
  expect(await screen.findByRole("heading", { name: "All is as it should be" })).toBeVisible();
  await waitFor(() =>
    expect(
      within(screen.getByRole("list", { name: "What we looked at" }))
        .getAllByRole("listitem")
        .map((li) =>
          li.textContent
            ?.split(": ")[1]
            ?.replace(/(None|As new|Version|Two|The last|Others).*/, ""),
        ),
    ).toEqual([
      "Harmful files",
      "WordPress, plugins and themes",
      "PHP",
      "Certificates",
      "Backups",
      "Mail in your name",
    ]),
  );
  expect(screen.getByText(/^Version 8.4, which gets repairs until .*2028/)).toBeVisible();
  await expectAccessible(container);
});

it("says what could be better, why, and puts that away for a year", async () => {
  const a = api(clean, { advice: [updates], sites: [site("shop")], fakes: FakesAdvice.READY });
  show(a);
  expect(
    await screen.findByRole("heading", { name: "Nothing is wrong. Two things could be better" }),
  ).toBeVisible();
  expect(screen.getByText("Tulip 1.9 → 1.10, and two more.")).toBeVisible();
  expect(
    screen.getByRole("link", { name: "Update it: The WordPress of shop has updates" }),
  ).toHaveAttribute("href", "/panel/projects/p1/sites/shop");
  expect(screen.getByRole("link", { name: /^Have fakes refused/ })).toHaveAttribute(
    "href",
    "/panel/projects/p1/email/shop.example",
  );
  fireEvent.click(screen.getByRole("button", { name: /^More: The WordPress of shop/ }));
  const side = await screen.findByRole("dialog", { name: "The WordPress of shop has updates" });
  expect(within(side).getByText("Pots 4 → 5")).toBeVisible();
  fireEvent.click(within(side).getByRole("button", { name: /^Not for us/ }));
  fireEvent.change(within(side).getByLabelText("Why (optional)"), {
    target: { value: "Our agency does." },
  });
  fireEvent.click(within(side).getByRole("button", { name: "Put it away" }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  fireEvent.click(await screen.findByRole("button", { name: /^What you have put away/ }));
  expect(screen.getByText(/Ada, .*: Our agency does\./)).toBeVisible();
  fireEvent.click(screen.getByRole("button", { name: /^On the list again/ }));
  await waitFor(() =>
    expect(a.asked).toEqual([
      "away wordpress-updates:p1:1 Our agency does.",
      "on the list wordpress-updates:p1:1",
    ]),
  );
});

it("keeps others out of a site with a switch", async () => {
  const a = api(clean, {
    sites: [site("shop"), site("journal", { wordpress: false })],
    modes: { shop: SiteFilterMode.TELL },
  });
  show(a);
  const attacks = await screen.findByRole("switch", { name: "Refuse attacks on shop" });
  expect(attacks).not.toBeChecked();
  expect(
    await screen.findByText("It only tells of them: 128 in the last seven days"),
  ).toBeVisible();
  expect(screen.getByRole("link", { name: "See them: attacks on shop" })).toHaveAttribute(
    "href",
    "/panel/projects/p1/sites/shop/filter",
  );
  fireEvent.click(attacks);
  await waitFor(() => expect(attacks).toBeChecked());
  expect(await screen.findByText("128 in the last seven days")).toBeVisible();
  fireEvent.click(screen.getByRole("switch", { name: "Slow down wrong passwords in shop" }));
  await waitFor(() => expect(a.asked).toEqual(["rules shop REFUSE 3", "sign-ins shop false"]));
  expect(screen.getByRole("switch", { name: "Refuse attacks on journal" })).not.toBeChecked();
  expect(screen.queryByRole("switch", { name: /passwords in journal/ })).toBeNull();
});

it("lets those who may only read do nothing", async () => {
  show(api(found, { advice: [updates], sites: [site("shop")] }), false);
  await screen.findByRole("list", { name: "Files found in shop" });
  await screen.findByText(/^Refuse attacks on shop/);
  expect(screen.queryByRole("switch")).toBeNull();
  // They can read why.
  expect(screen.getAllByRole("button").map((b) => b.textContent)).toEqual([
    "More",
    "More",
    "Plugins and themes that nobody could compare One",
  ]);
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
