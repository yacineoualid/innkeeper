// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  AccountSchema,
  AccountState,
  BringService,
  BringState,
  ComparisonState,
  ComparisonWord,
  DomainPlace,
  ListBroughtDomainsResponseSchema,
  MovePart,
  MoveWord,
  type ReadBringingRequest,
  ReadBringingResponseSchema,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { StepUpProvider } from "../StepUp.tsx";
import { expectAccessible, renderWithApi, signedIn } from "../test-utils.tsx";
import { BringOffer, BringPage } from "./Bring.tsx";

type Reading = MessageInitShape<typeof ReadBringingResponseSchema>;

const project = (permissions = ["projects.make"]) =>
  create(AccountSchema, { id: "p1", name: "bakery", state: AccountState.READY, permissions });

const list: Reading["lines"] = [
  { part: MovePart.FILES, word: MoveWord.COMES, name: "home", text: "12 files." },
  { part: MovePart.SITES, word: MoveWord.COMES, name: "example.com", text: "PHP 8.2." },
  {
    part: MovePart.DATABASES,
    word: MoveWord.CHANGES,
    name: "anna_shop",
    text: "It is bakery_shop here, and the settings of its site are changed to that.",
  },
  { part: MovePart.JOBS, word: MoveWord.COMES, name: "cron", text: "At */5 * * * *" },
];

/** A control plane whose answer is up to the test. */
function show(
  read: (r: ReadBringingRequest) => Reading,
  {
    page = true,
    role = "",
    permissions = ["projects.make"],
    domains = {},
  }: {
    page?: boolean;
    role?: string;
    permissions?: string[];
    domains?: MessageInitShape<typeof ListBroughtDomainsResponseSchema>;
  } = {},
) {
  const calls: string[] = [];
  const called = (what: string) => {
    calls.push(what);
    return {};
  };
  const p = project(permissions);
  const view = renderWithApi(
    <StepUpProvider>
      {page ? <BringPage project={p} /> : <BringOffer project={p} />}
    </StepUpProvider>,
    createRouterTransport(({ service }) => {
      signedIn(service, { role, permissions: role ? ["projects.manage"] : [] });
      service(BringService, {
        readBringing: (r) =>
          create(ReadBringingResponseSchema, { mostBytes: 5n << 30n, ...read(r) }),
        beginUpload: (r) => {
          called(`begin ${r.name} ${r.size}`);
          return { have: 0n };
        },
        uploadPart: (r) => {
          called(`part ${r.offset} ${r.data.length}`);
          return { have: r.offset + BigInt(r.data.length) };
        },
        fillProject: (r) => called(`fill ${r.choices?.timeZone} ${r.choices?.leaveOut.join(" ")}`),
        fillAgain: () => called("again"),
        openProject: () => called("open"),
        giveUpBringing: () => called("give up"),
        listBroughtDomains: (r) => {
          called(r.again ? "look again" : "look");
          return create(ListBroughtDomainsResponseSchema, domains);
        },
      });
    }),
  );
  return { ...view, calls };
}

const archive = (have: bigint) => ({
  name: "backup-anna.tar.gz",
  size: 100n << 20n,
  have,
  deletedOn: timestampFromDate(new Date("2027-01-12T10:00:00Z")),
});

describe("the offer on the overview", () => {
  it("is for customers with an empty project", async () => {
    show(() => ({}), { page: false });
    expect(await screen.findByRole("link", { name: "Bring your site here" })).toHaveAttribute(
      "href",
      "/panel/projects/p1/bring",
    );
  });

  it.each([
    ["with something in it", { inTheWay: ["a database"] }, {}],
    ["where the host does it", { notPossible: "Ask your host." }, {}],
    ["for the staff", {}, { role: "owner" }],
    ["that somebody may not remove", {}, { permissions: ["hosting.manage"] }],
  ])("is not there for a project %s", async (_, reading, who) => {
    const read = vi.fn(() => reading);
    const { container } = show(read, { page: false, ...who });
    if (!("permissions" in who)) await waitFor(() => expect(read).toHaveBeenCalled());
    await new Promise((r) => setTimeout(r, 20));
    expect(container).toBeEmptyDOMElement();
  });

  it("leads back to what was begun, for the staff as well", async () => {
    show(() => ({ archive: archive(100n << 20n), state: BringState.FILLED }), {
      page: false,
      role: "owner",
    });
    expect(await screen.findByText("Your site is here")).toBeVisible();
    expect(screen.getByRole("link", { name: "Go on with it" })).toBeVisible();
  });
});

describe("the page", () => {
  it("says how to get a backup, and uploads it", async () => {
    let done = false;
    const { calls, container } = show(() =>
      done
        ? {
            archive: archive(100n << 20n),
            state: BringState.LOOKING,
            bytesRead: 5n << 20n,
            bytes: 100n << 20n,
          }
        : {},
    );
    expect(await screen.findByText(/Have cPanel make a full backup/)).toBeVisible();
    await expectAccessible(container);
    const input = screen.getByLabelText("Your backup");
    fireEvent.change(input, { target: { files: [new File(["x"], "site.zip")] } });
    expect(await screen.findByText(/This is not a full backup of cPanel/)).toBeVisible();
    expect(calls).toEqual([]);
    done = true;
    fireEvent.change(input, {
      target: { files: [new File([new Uint8Array(1.5 * (1 << 20))], "backup-anna.tar.gz")] },
    });
    expect(
      await screen.findByText(/We look into your backup.*5\.0 MiB of 100 MiB are read/),
    ).toBeVisible();
    expect(calls).toEqual([
      "begin backup-anna.tar.gz 1572864",
      "part 0 1048576",
      "part 1048576 524288",
    ]);
  });

  it("goes on with half of a file, or deletes it", async () => {
    const { calls } = show(() => ({ archive: archive(40n << 20n) }));
    expect(await screen.findByText(/40\.0 MiB of 100 MiB are here/)).toBeVisible();
    expect(screen.getByRole("button", { name: "Choose it again" })).toBeEnabled();
    fireEvent.click(screen.getByRole("button", { name: "Delete the backup" }));
    fireEvent.click(await screen.findByRole("button", { name: "Delete it" }));
    await waitFor(() => expect(calls).toEqual(["give up"]));
  });

  it("says what is in the way, and why it cannot be", async () => {
    show(() => ({ inTheWay: ["2 databases", "a process or a job"] }));
    expect(await screen.findByText(/It has 2 databases and a process or a job\./)).toBeVisible();
    expect(screen.getByRole("button", { name: "Choose the backup" })).toBeDisabled();
  });

  it("shows the list, and fills the project as somebody chose", async () => {
    const { calls, container } = show((r) => {
      const out = r.choices?.leaveOut.includes("example.com");
      return {
        archive: archive(100n << 20n),
        state: BringState.LOOKED,
        domain: "example.com",
        accountName: "anna",
        undecided: !out,
        lines: list?.map((l) =>
          l.name !== "example.com"
            ? l
            : out
              ? { ...l, word: MoveWord.STAYS, text: "You left it out." }
              : { ...l, word: MoveWord.DECIDE, text: "Somebody else here has it." },
        ),
      };
    });
    const fill = await screen.findByRole("button", { name: "Bring it here" });
    expect(fill).toBeDisabled();
    expect(screen.getByText(/It is bakery_shop here/)).toBeVisible();
    await expectAccessible(container);
    fireEvent.click(screen.getByRole("button", { name: "Leave it out: example.com" }));
    fireEvent.change(screen.getByLabelText(/Time zone of your jobs/), {
      target: { value: "Europe/Paris" },
    });
    await waitFor(() => expect(fill).toBeEnabled(), { timeout: 3000 });
    fireEvent.click(fill);
    await waitFor(() => expect(calls).toEqual(["fill Europe/Paris example.com"]));
  });

  it("asks before it empties the project", async () => {
    const { calls } = show(() => ({
      archive: archive(100n << 20n),
      state: BringState.FAILED,
      problem: "The disk is full.",
    }));
    expect(await screen.findByText("The disk is full.")).toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: "Try it again" }));
    await waitFor(() => expect(calls).toEqual(["again"]));
    fireEvent.click(screen.getByRole("button", { name: "Give it up" }));
    fireEvent.click(await screen.findByRole("button", { name: "Empty bakery" }));
    await waitFor(() => expect(calls).toEqual(["again", "give up"]));
  });

  it("goes live once somebody has looked, with what did not come and how it compares", async () => {
    const { calls, container } = show(() => ({
      archive: archive(100n << 20n),
      state: BringState.FILLED,
      domain: "example.com",
      lines: list,
      report: {
        files: 12n,
        folders: 3n,
        bytes: 5n << 20n,
        names: [
          { from: "anna_shop", to: "bakery_shop", count: 1n, files: ["public_html/config.php"] },
        ],
      },
      refused: [{ part: MovePart.FTP, name: "camera", text: "There are too many." }],
      comparison: { state: ComparisonState.COMPARED, word: ComparisonWord.SAME },
      comparedSites: [
        {
          host: "example.com",
          word: ComparisonWord.SAME,
          pages: [{ path: "/", word: ComparisonWord.SAME }],
        },
      ],
    }));
    expect(await screen.findByText("Your site is here, and nobody else sees it")).toBeVisible();
    expect(screen.getByRole("list", { name: "What did not come after all" })).toHaveTextContent(
      "There are too many.",
    );
    expect(screen.getByText("One name was changed in the settings of the sites")).toBeVisible();
    expect(screen.getByRole("list", { name: "Sites on both servers" })).toBeVisible();
    await expectAccessible(container);
    fireEvent.click(screen.getByRole("button", { name: "Go live" }));
    await waitFor(() => expect(calls).toEqual(["open"]));
  });

  it("says what to change for each domain", async () => {
    const { calls, container } = show(
      () => ({
        archive: archive(100n << 20n),
        state: BringState.OPEN,
        openedAt: timestampFromDate(new Date()),
      }),
      {
        domains: {
          ourNameServers: ["ns1.host.example", "ns2.host.example"],
          domains: [
            {
              name: "example.com",
              web: DomainPlace.OLD,
              hasMail: true,
              mail: DomainPlace.OLD,
              servers: DomainPlace.OLD,
              nameServers: ["ns1.old.example"],
              zoneHere: true,
              records: [
                { type: "A", name: "example.com", before: "198.51.100.7", after: "192.0.2.10" },
              ],
            },
            {
              name: "example.net",
              web: DomainPlace.ELSE,
              servers: DomainPlace.ELSE,
              nameServers: ["ns1.else.example", "ns2.else.example"],
              records: [
                { type: "A", name: "example.net", before: "198.51.100.7", after: "192.0.2.10" },
                { type: "AAAA", name: "example.net", before: "2001:db8::7" },
              ],
            },
            { name: "example.org", web: DomainPlace.HERE, servers: DomainPlace.ELSE },
          ],
        },
      },
    );
    const rows = within(await screen.findByRole("list", { name: "Your domains" }));
    expect(rows.getByLabelText("Name server 2 for example.com")).toHaveValue("ns2.host.example");
    expect(rows.getByText("Or change these records where its DNS is now")).toBeVisible();
    expect(
      rows.getByText(/its name servers are ns1.else.example and ns2.else.example/),
    ).toBeVisible();
    expect(rows.getByLabelText("New value of A example.net")).toHaveValue("192.0.2.10");
    expect(rows.getByText("Delete it.")).toBeVisible();
    expect(rows.getByText("Come here")).toBeVisible();
    await expectAccessible(container);
    fireEvent.click(screen.getByRole("button", { name: "Look again" }));
    await waitFor(() => expect(calls).toContain("look again"));
    fireEvent.click(screen.getByRole("button", { name: "Delete the backup now" }));
    await waitFor(() => expect(calls).toContain("give up"));
  });

  it("says that the backup is being deleted, and looks until it is gone", async () => {
    const whole = archive(100n << 20n);
    let looks = 0;
    // The server needs a moment, and the page reads before that.
    show(() => ({
      state: BringState.OPEN,
      archive: ++looks === 1 ? whole : looks < 4 ? { ...whole, going: true } : undefined,
    }));
    fireEvent.click(await screen.findByRole("button", { name: "Delete the backup now" }));
    expect(await screen.findByText("Your backup is being deleted here.")).toBeVisible();
    expect(screen.queryByRole("button", { name: "Delete the backup now" })).toBeNull();
    await waitFor(
      () => expect(screen.queryByText("Your backup is being deleted here.")).toBeNull(),
      { timeout: 8000 },
    );
    expect(looks).toBeGreaterThan(3);
  }, 15_000);

  it("does not go on with a backup that is being deleted", async () => {
    show(() => ({ archive: { ...archive(40n << 20n), going: true } }));
    expect(await screen.findByText("Your backup is being deleted here.")).toBeVisible();
    expect(screen.queryByRole("button", { name: "Choose it again" })).toBeNull();
  });

  it("shows what the control plane refuses", async () => {
    show(() => {
      throw new ConnectError("there is no such project", Code.NotFound);
    });
    expect(await screen.findByText(/There is no such project/)).toBeVisible();
  });
});
