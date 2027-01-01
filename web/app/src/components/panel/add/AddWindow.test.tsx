// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  AgainService,
  ChangeService,
  DatabaseEngine,
  DatabaseService,
  DatabaseState,
  DomainBesideOthersSchema,
  DomainFree,
  type FindRecordsResponseSchema,
  type FoundDomainSchema,
  HostingService,
  LimitKind,
  ListMailResponseSchema,
  MailboxSchema,
  MailDomainSchema,
  MailRecordPurpose,
  type MailRecordSchema,
  MailRecordState,
  MailService,
  MailState,
  Period,
  PlanService,
  ProductKind,
  SetupService,
  SiteService,
  SubscriptionService,
  ZoneService,
} from "@innkeeper/api";
import { useLocation } from "@tanstack/react-router";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeAll, describe, expect, it, vi } from "vitest";
import { Permission } from "../../../lib/session.ts";
import { Feature } from "../../../lib/setup.ts";
import type { Adding } from "../../../lib/windows.ts";
import { expectAccessible, loadWindows, renderWithApi, signedIn } from "../../test-utils.tsx";
import { AddWindow } from "./AddWindow.tsx";

const gib = 1n << 30n;
const euros = (units: bigint) => ({ units, currency: "EUR", decimals: 2 });
const anna = {
  user: { id: "u1", name: "Anna" },
  customers: [
    {
      customerId: "c1",
      name: "Annas Tulips",
      permissions: [Permission.BillingManage, Permission.HostingManage],
    },
  ],
};

const there = (purpose: MailRecordPurpose, more: object = {}) => ({
  purpose,
  state: MailRecordState.THERE,
  byItself: true,
  ...more,
});
const allThere = [
  there(MailRecordPurpose.MX),
  there(MailRecordPurpose.SETTINGS),
  there(MailRecordPurpose.WEBMAIL),
];
const tulips = { id: "d1", projectId: "p1", name: "tulips.example", state: MailState.READY };

interface World {
  mail?: MessageInitShape<typeof ListMailResponseSchema>;
  records?: MessageInitShape<typeof MailRecordSchema>[];
  zones?: string[];
  nameServers?: string[];
  sites?: string[];
  limits?: { kind: LimitKind; most: bigint; used: bigint }[];
  sells?: boolean;
  names?: MessageInitShape<typeof FoundDomainSchema>[];
  found?: MessageInitShape<typeof FindRecordsResponseSchema>;
  refuse?: Record<string, (req: never) => ConnectError | undefined>;
  staff?: boolean;
}

function Where() {
  const at = useLocation();
  return <p data-testid="where">{`${at.pathname} ${JSON.stringify(at.state.asked ?? null)}`}</p>;
}

function show(add: Adding, world: World = {}) {
  const did = vi.fn();
  const closed = vi.fn();
  const take = (what: string, req: unknown) => {
    did(
      what,
      JSON.parse(
        JSON.stringify(req, (k, v) =>
          k.startsWith("$") ? undefined : typeof v === "bigint" ? Number(v) : v,
        ),
      ),
    );
    const e = world.refuse?.[what]?.(req as never);
    if (e) throw e;
  };
  let domains = (world.mail?.domains ?? [tulips]).map((d) => create(MailDomainSchema, d));
  let boxes = (
    world.mail?.mailboxes ?? [{ id: "b1", domainId: "d1", address: "hello@tulips.example" }]
  ).map((m) => create(MailboxSchema, m));
  const zones = (world.zones ?? []).map((name) => ({ id: `z-${name}`, name }));
  renderWithApi(
    <>
      <AddWindow add={add} onClose={closed} />
      <Where />
    </>,
    createRouterTransport(({ service }) => {
      signedIn(service, world.staff ? undefined : anna);
      service(SetupService, {
        getInstallation: () => ({
          setupFinished: true,
          features: world.sells === false ? [] : [Feature.Commerce],
        }),
      });
      service(HostingService, {
        listAccounts: () => ({ accounts: [{ id: "p1", name: "anna", customerId: "c1" }] }),
      });
      service(SiteService, {
        listSites: () => ({
          sites: (world.sites ?? []).map((name) => ({ id: name, name, domains: [{ name }] })),
        }),
      });
      service(PlanService, {
        readProjectLimits: () => ({ limits: { planName: "Start", limits: world.limits ?? [] } }),
      });
      service(SubscriptionService, {
        listSubscriptions: () => ({
          subscriptions: [
            {
              id: "s1",
              projectId: "p1",
              kind: ProductKind.HOSTING,
              canChange: true,
              price: { id: "p-start", period: Period.MONTH },
            },
          ],
        }),
      });
      service(ChangeService, {
        listChoices: () => ({
          choices: [
            {
              productName: "Shop",
              price: { id: "p-shop", period: Period.MONTH },
              pays: euros(2400n),
              atOnce: true,
              limits: [{ kind: LimitKind.MAILBOXES, most: 25n }],
            },
          ],
        }),
        changeSubscription: (req) => {
          take("change", req);
          return {};
        },
      });
      service(MailService, {
        listMail: () =>
          create(ListMailResponseSchema, {
            server: "mail.host.example",
            usualSizeBytes: 5n * gib,
            webmail: true,
            ...world.mail,
            domains,
            mailboxes: boxes,
          }),
        addMailDomain: (req) => {
          take("domain", req);
          const domain = create(MailDomainSchema, {
            id: "d2",
            projectId: "p1",
            name: req.name,
            state: MailState.APPLYING,
          });
          domains = [...domains, domain];
          return { domain };
        },
        createMailbox: (req) => {
          take("mailbox", req);
          const name = domains.find((d) => d.id === req.domainId)?.name;
          const mailbox = create(MailboxSchema, {
            id: "b2",
            domainId: req.domainId,
            address: `${req.name}@${name}`,
          });
          boxes = [...boxes, mailbox];
          return { mailbox, password: req.password ? "" : "kwm4t-8rzh2" };
        },
        listMailRecords: () => ({ records: world.records ?? allThere }),
      });
      service(ZoneService, {
        listZones: () => ({
          zones,
          nameServers: world.nameServers ?? ["ns1.host.example", "ns2.host.example"],
        }),
        findRecords: (req) => {
          take("records", req);
          return {
            domain: req.domain,
            nameServers: ["ns1.old.example"],
            records: [
              { name: "@", type: "A", ttl: 300, data: "192.0.2.1" },
              { name: "@", type: "MX", ttl: 300, data: "10 mail.old.example." },
            ],
            ...world.found,
          };
        },
        createZone: (req) => {
          take("zone", req);
          const zone = { id: "z9", name: req.name };
          zones.push(zone);
          return { zone };
        },
      });
      service(AgainService, {
        listGoods: () => ({ shop: { open: true, language: "en" }, domains: true, leadsHere: true }),
        findDomains: (req) => {
          take("names", req);
          return { found: { label: req.text.split(".")[0], domains: world.names ?? [] } };
        },
      });
      service(DatabaseService, {
        listDatabases: () => ({ databases: [{ id: "db1", state: DatabaseState.READY }] }),
        createDatabase: (req) => {
          take("database", req);
          return {
            database: {
              id: "db1",
              engine: req.engine,
              name: `anna_${req.name}`,
              host: "localhost",
              port: 3306,
            },
            ...(req.userName && {
              user: { id: "u1", name: `anna_${req.userName}` },
              password: "v7Qm2LxT",
            }),
          };
        },
      });
    }),
  );
  return { did, closed };
}

const click = (name: string | RegExp) => fireEvent.click(screen.getByRole("button", { name }));
const type = (label: string, value: string) =>
  fireEvent.change(screen.getByLabelText(label), { target: { value } });
const called = (did: ReturnType<typeof vi.fn>, what: string) =>
  did.mock.calls.filter(([w]) => w === what).map(([, req]) => req);
const copies = () => {
  const writeText = vi.fn((_: string) => Promise.resolve());
  vi.stubGlobal("navigator", { ...navigator, clipboard: { writeText } });
  return writeText;
};

beforeAll(loadWindows);
afterEach(() => vi.unstubAllGlobals());

describe("a mailbox", () => {
  const mailbox: Adding = { what: "mailbox", projectId: "p1" };

  it("takes a name, and hands on all that one needs", async () => {
    const writeText = copies();
    const { did, closed } = show(mailbox);
    const name = await screen.findByLabelText("Its address");
    await waitFor(() => expect(name).toHaveFocus());
    type("Its address", "hello");
    expect(screen.getByText("hello@tulips.example is there already.")).toBeVisible();
    type("Its address", "Lea");
    expect(screen.getByRole("status")).toHaveTextContent("lea@tulips.example is free.");
    expect(screen.getByText("It gets 5 GiB, and a password that we make.")).toBeVisible();
    await expectAccessible();
    click("Add it");
    expect(await screen.findByText("kwm4t-8rzh2")).toBeVisible();
    expect(screen.getByRole("dialog", { name: "lea@tulips.example is there" })).toBeVisible();
    expect(called(did, "domain")).toEqual([]);
    expect(called(did, "mailbox")).toEqual([
      expect.objectContaining({
        domainId: "d1",
        name: "lea",
        sizeBytes: Number(5n * gib),
        password: "",
      }),
    ]);
    // The code has the address in it, and never the password.
    expect(
      await screen.findByRole("img", {
        name: /code for the camera .* autoconfig\.tulips\.example/,
      }),
    ).toBeVisible();
    const page = "https://autoconfig.tulips.example/?address=lea%40tulips.example";
    expect(screen.getByRole("link", { name: "Open it here" })).toHaveAttribute("href", page);
    await expectAccessible();
    fireEvent.click(screen.getByLabelText("Browser"));
    expect(screen.getByRole("link", { name: "webmail.tulips.example" })).toBeVisible();
    fireEvent.click(screen.getByLabelText("Computer"));
    expect(screen.getByRole("link", { name: "a file with the settings" })).toBeVisible();
    click("Copy all of it, to hand it on");
    const text = writeText.mock.calls[0]?.[0];
    expect(text).toContain("Address: lea@tulips.example\nPassword: kwm4t-8rzh2");
    expect(text).toContain(page);
    expect(closed).not.toHaveBeenCalled();
    click("Done");
    expect(closed).toHaveBeenCalled();
  });

  it("begins with the name and the domain that somebody came with", async () => {
    show(
      { ...mailbox, domain: "www.fair.example", name: "lea" },
      { zones: ["fair.example"], sites: ["bikes.example"] },
    );
    expect(await screen.findByLabelText("Its address")).toHaveValue("lea");
    const domain = screen.getByLabelText("Domain");
    expect(domain).toHaveValue("fair.example");
    expect(
      within(domain)
        .getAllByRole("option")
        .map((o) => o.textContent),
    ).toEqual(["@tulips.example", "@fair.example", "@bikes.example", "Another domain…"]);
    // Whoever types the whole address means that domain.
    type("Its address", "Tom@bikes.example");
    expect(domain).toHaveValue("bikes.example");
    expect(screen.getByRole("status")).toHaveTextContent("bikes.example has no mail here yet");
    type("Its address", "tom@far.example");
    click("Add it");
    expect(screen.getByText(/Choose the domain beside it/)).toBeVisible();
  });

  it("gives a domain its mail with the first mailbox", async () => {
    const { did } = show(mailbox, {
      mail: { domains: [], mailboxes: [] },
      records: [
        {
          purpose: MailRecordPurpose.MX,
          state: MailRecordState.OTHER,
          found: ["10 mail.old.example."],
        },
        { purpose: MailRecordPurpose.SETTINGS, state: MailRecordState.MISSING },
      ],
    });
    await screen.findByLabelText("Its address");
    click("Add it");
    expect(screen.getByText("Enter what is before the @, such as anna.")).toBeVisible();
    expect(screen.getByText("Enter a domain, such as example.com.")).toBeVisible();
    type("Its address", "lea");
    type("Which domain?", " https://www.Tulips.example ");
    click("Add it");
    // Nobody's mail is lost: it says that it still arrives elsewhere.
    expect(await screen.findByText(/still arrives elsewhere/)).toBeVisible();
    expect(called(did, "domain")).toEqual([
      { projectId: "p1", name: "tulips.example", besideOthers: false },
    ]);
    expect(called(did, "mailbox")[0].domainId).toBe("d2");
    // No code, as nobody finds the page behind it.
    expect(screen.queryByRole("img")).toBeNull();
    expect(screen.getByText("mail.host.example, port 993, SSL/TLS")).toBeVisible();
    expect(screen.getByRole("link", { name: "let it come here" })).toHaveAttribute(
      "href",
      "/panel/projects/p1/email",
    );
  });

  it("does not add the domain twice if the mailbox is refused", async () => {
    let first = true;
    const { did } = show(mailbox, {
      mail: { domains: [], mailboxes: [] },
      zones: ["tulips.example"],
      refuse: {
        mailbox: () => {
          const e = first ? new ConnectError("the server is busy", Code.Unavailable) : undefined;
          first = false;
          return e;
        },
      },
    });
    await screen.findByLabelText("Its address");
    type("Its address", "lea");
    click("Add it");
    expect(await screen.findByText(/server is busy/i)).toBeVisible();
    click("Add it");
    expect(await screen.findByText("kwm4t-8rzh2")).toBeVisible();
    expect(called(did, "domain")).toHaveLength(1);
    expect(called(did, "mailbox")).toHaveLength(2);
  });

  it("asks staff before a domain is beside somebody else's", async () => {
    const { did } = show(mailbox, {
      mail: { domains: [], mailboxes: [] },
      zones: ["tulips.example"],
      refuse: {
        domain: ((req: { besideOthers: boolean }) =>
          req.besideOthers
            ? undefined
            : new ConnectError("somebody else has it", Code.FailedPrecondition, undefined, [
                {
                  desc: DomainBesideOthersSchema,
                  value: { domain: "tulips.example", other: "x.tulips.example", project: "bikes" },
                },
              ])) as (req: never) => ConnectError | undefined,
      },
    });
    await screen.findByLabelText("Its address");
    type("Its address", "lea");
    click("Add it");
    fireEvent.click(await screen.findByRole("button", { name: "Add tulips.example all the same" }));
    expect(await screen.findByText("kwm4t-8rzh2")).toBeVisible();
    expect(called(did, "domain").map((r) => r.besideOthers)).toEqual([false, true]);
  });

  it("takes a password of one's own, and shows none then", async () => {
    const { did } = show(mailbox);
    await screen.findByLabelText("Its address");
    type("Its address", "lea");
    click("More");
    fireEvent.click(screen.getByLabelText("Type a password of your own"));
    click("More");
    click("Add it");
    // What is missing comes into view again.
    expect(await screen.findByText("Enter the password, or let us make one.")).toBeVisible();
    type("Password", "correct horse battery");
    type("Size (GiB)", "none");
    click("Add it");
    expect(screen.getByText("Enter a size from 0.01 to 1,024 GiB.")).toBeVisible();
    type("Size (GiB)", "2");
    await expectAccessible();
    click("Add it");
    expect(await screen.findByText("Its password is the one that you have typed.")).toBeVisible();
    expect(called(did, "mailbox")).toEqual([
      expect.objectContaining({ password: "correct horse battery", sizeBytes: Number(2n * gib) }),
    ]);
  });

  it("says that the plan is full before anybody types, with the next one", async () => {
    const { did } = show(mailbox, {
      limits: [{ kind: LimitKind.MAILBOXES, most: 5n, used: 5n }],
    });
    expect(
      await screen.findByText("Your plan has room for five mailboxes, and all five are there."),
    ).toBeVisible();
    expect(screen.queryByLabelText("Its address")).toBeNull();
    const next = await screen.findByRole("region", { name: "What comes next" });
    expect(next).toHaveTextContent(/Shop€24\.00/);
    await expectAccessible();
    click("Change to Shop");
    await waitFor(() =>
      expect(called(did, "change")).toEqual([
        expect.objectContaining({ subscriptionId: "s1", priceId: "p-shop" }),
      ]),
    );
  });

  it("says why there can be no mail", async () => {
    show(mailbox, { mail: { server: "", why: "The server has no name of its own yet." } });
    expect(await screen.findByText("The server has no name of its own yet.")).toBeVisible();
  });
});

describe("a domain", () => {
  const domain: Adding = { what: "domain", projectId: "p1" };
  const fair = (free: DomainFree, more: object = {}) => ({
    name: "fair.example",
    free,
    priceId: "p1",
    each: euros(1490n),
    ...more,
  });
  const shop = { name: "fair.shop", free: DomainFree.YES, priceId: "p2", each: euros(3400n) };

  it("says what a free one costs, and orders it on the next page", async () => {
    const { did, closed } = show(domain, { names: [fair(DomainFree.YES), shop] });
    const field = await screen.findByLabelText("Which one?");
    await waitFor(() => expect(field).toHaveFocus());
    for (const v of ["f", "fair", "fair.", " https://www.Fair.example/x "]) type("Which one?", v);
    fireEvent.submit(screen.getByRole("form", { name: "New domain" }));
    expect(await screen.findByText("fair.example is free")).toBeVisible();
    // It was asked once, and its DNS not at all.
    expect(called(did, "names").map((r) => r.text)).toEqual(["fair.example"]);
    expect(called(did, "records")).toEqual([]);
    expect(screen.getByRole("status")).toHaveTextContent("€14.90 a year, tax included");
    expect(screen.getByRole("button", { name: /fair\.shop/ })).toHaveTextContent("€34.00");
    await expectAccessible();
    fireEvent.click(screen.getByRole("link", { name: "Take it for €14.90" }));
    await waitFor(() =>
      expect(screen.getByTestId("where")).toHaveTextContent(
        `/panel/order ${JSON.stringify({ open: "order", which: "fair.example", part: "take", projectId: "p1" })}`,
      ),
    );
    expect(closed).toHaveBeenCalled();
  });

  it("leads one here that somebody has, with what is in its DNS", async () => {
    const { did } = show(domain, { names: [fair(DomainFree.NO, { canMove: true }), shop] });
    await screen.findByLabelText("Which one?");
    type("Which one?", "fair.example");
    expect(await screen.findByText("Somebody has it already. Is it you?")).toBeVisible();
    const lead = await screen.findByRole("button", { name: /Yes: lead it here.*We found 2 lines/ });
    expect(screen.getByRole("link", { name: /Yes: move it here altogether/ })).toHaveTextContent(
      "€14.90 a year",
    );
    await expectAccessible();
    fireEvent.click(lead);
    const servers = await screen.findByRole("list", { name: "Name servers" });
    expect(servers).toHaveTextContent(/ns1\.host\.example.*ns2\.host\.example/);
    expect(screen.getByRole("dialog", { name: "fair.example is here" })).toBeVisible();
    expect(called(did, "zone")[0]).toMatchObject({ name: "fair.example", besideOthers: false });
    expect(called(did, "zone")[0].records).toHaveLength(2);
    expect(screen.getByText(/nobody can ask for all of them/)).toBeVisible();
    await expectAccessible();
    fireEvent.click(screen.getByRole("link", { name: "Look through its records" }));
    await waitFor(() =>
      expect(screen.getByTestId("where")).toHaveTextContent(
        `/panel/projects/p1/domains ${JSON.stringify({ open: "domain", which: "fair.example" })}`,
      ),
    );
  });

  it("warns of what breaks a move", async () => {
    show(domain, {
      sells: false,
      found: {
        nameServers: ["amy.ns.cloudflare.com"],
        registrySigned: true,
        incomplete: true,
        leftOut: ["SPF record of fair.example: old"],
      },
    });
    await screen.findByLabelText("Which one?");
    type("Which one?", "fair.example");
    fireEvent.click(await screen.findByRole("button", { name: /We found 2 lines/ }));
    expect(await screen.findByText("First: this domain is signed (DNSSEC)")).toBeVisible();
    expect(screen.getByText("Its DNS is at Cloudflare")).toBeVisible();
    expect(screen.getByText("SPF record of fair.example: old")).toBeVisible();
    expect(screen.getByText(/some questions had no answer/)).toBeVisible();
  });

  it("chooses another one that is free with one click", async () => {
    show(domain, { names: [fair(DomainFree.NO), shop] });
    await screen.findByLabelText("Which one?");
    type("Which one?", "fair.example");
    fireEvent.click(await screen.findByRole("button", { name: /fair\.shop/ }));
    expect(await screen.findByText("fair.shop is free")).toBeVisible();
    expect(screen.getByLabelText("Which one?")).toHaveValue("fair.shop");
  });

  it("finds endings for a name that has none", async () => {
    const { did } = show(domain, { names: [fair(DomainFree.YES), shop] });
    await screen.findByLabelText("Which one?");
    type("Which one?", "fair");
    const free = await screen.findByRole("region", { name: "Free names" });
    expect(within(free).getAllByRole("button")).toHaveLength(2);
    expect(called(did, "records")).toEqual([]);
  });

  it("adds one that nobody has, if somebody wants it all the same", async () => {
    const { did } = show(domain, { sells: false, found: { nameServers: [], records: [] } });
    await screen.findByLabelText("Which one?");
    type("Which one?", "fair");
    expect(await screen.findByText("Enter the whole name, such as example.com.")).toBeVisible();
    type("Which one?", "fair.example");
    expect(await screen.findByText(/Nobody has fair\.example/)).toBeVisible();
    click("Add it all the same");
    expect(await screen.findByText("Register it with these name servers")).toBeVisible();
    expect(called(did, "names")).toEqual([]);
  });

  it("says that one is here already", async () => {
    const { did } = show(domain, { zones: ["fair.example"] });
    await screen.findByLabelText("Which one?");
    type("Which one?", "fair.example");
    expect(await screen.findByText(/It is here already/)).toBeVisible();
    type("Which one?", "news.fair.example");
    expect(await screen.findByText(/It belongs to fair\.example/)).toBeVisible();
    expect(did).not.toHaveBeenCalled();
  });

  it("lets staff add one beside somebody else's", async () => {
    const { did } = show(domain, {
      staff: true,
      refuse: {
        records: ((req: { besideOthers: boolean }) =>
          req.besideOthers
            ? undefined
            : new ConnectError(
                "fair.example is somebody else's here",
                Code.FailedPrecondition,
                {},
                [
                  {
                    desc: DomainBesideOthersSchema,
                    value: { domain: "fair.example", other: "fair.example", project: "bert" },
                  },
                ],
              )) as (req: never) => ConnectError | undefined,
      },
    });
    await screen.findByLabelText("Which one?");
    type("Which one?", "fair.example");
    fireEvent.click(await screen.findByRole("button", { name: "Add fair.example all the same" }));
    fireEvent.click(await screen.findByRole("button", { name: /We found 2 lines/ }));
    await waitFor(() => expect(called(did, "zone")[0]?.besideOthers).toBe(true));
  });

  it("stays where it is if the host has no name servers", async () => {
    const { did } = show(domain, { sells: false, nameServers: [] });
    await screen.findByLabelText("Which one?");
    type("Which one?", "fair.example");
    expect(await screen.findByText(/Your host has no name servers/)).toBeVisible();
    expect(did).not.toHaveBeenCalled();
  });
});

describe("a database", () => {
  const database: Adding = { what: "database", projectId: "p1" };

  it("takes what it is for, and shows its password once", async () => {
    const writeText = copies();
    const { did } = show(database);
    await screen.findByLabelText("What is it for?");
    click("Add it");
    expect(screen.getByText("Say in a word or two what it is for.")).toBeVisible();
    type("What is it for?", "News letters!");
    expect(await screen.findByText("anna_news_letters")).toBeVisible();
    await expectAccessible();
    click("Add it");
    expect(await screen.findByText("v7Qm2LxT")).toBeVisible();
    expect(called(did, "database")).toEqual([
      {
        projectId: "p1",
        engine: DatabaseEngine.MARIADB,
        name: "news_letters",
        userName: "news_letters",
      },
    ]);
    expect(await screen.findByText(/It is ready/)).toBeVisible();
    await expectAccessible();
    click("Copy all of it");
    expect(writeText.mock.calls[0]?.[0]).toContain(
      "mysql://anna_news_letters:v7Qm2LxT@127.0.0.1:3306/anna_news_letters",
    );
  });

  it("offers another user name for PostgreSQL, or none", async () => {
    const { did } = show(database);
    await screen.findByLabelText("What is it for?");
    type("What is it for?", "wp");
    fireEvent.click(screen.getByRole("radio", { name: "PostgreSQL" }));
    click("More");
    expect(screen.getByLabelText("User name")).toHaveValue("wp_app");
    fireEvent.click(screen.getByLabelText("A user of its own, who may do everything in it"));
    expect(screen.queryByLabelText("User name")).toBeNull();
    click("Add it");
    expect(await screen.findByRole("dialog", { name: "anna_wp is there" })).toBeVisible();
    expect(screen.queryByText("Its password")).toBeNull();
    expect(called(did, "database")[0]).toMatchObject({
      engine: DatabaseEngine.POSTGRESQL,
      userName: "",
    });
  });
});
