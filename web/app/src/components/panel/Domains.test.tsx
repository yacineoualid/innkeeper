// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  CreateZoneResponseSchema,
  DnssecState,
  DomainBesideOthersSchema,
  FindRecordsResponseSchema,
  GetZoneResponseSchema,
  GetZoneVersionResponseSchema,
  ListZonesResponseSchema,
  ListZoneVersionsResponseSchema,
  LookAtZoneResponseSchema,
  PutZoneBackResponseSchema,
  ReadZoneFileResponseSchema,
  RecordProblemsSchema,
  RemovedZoneSchema,
  RemoveZoneResponseSchema,
  SaveRecordsResponseSchema,
  WriteZoneFileResponseSchema,
  type Zone,
  ZoneSchema,
  ZoneService,
  ZoneState,
  ZoneUse,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import type { ZoneRecord } from "../../lib/zones.ts";
import { StepUpProvider } from "../StepUp.tsx";
import { expectAccessible, renderWithApi, signedIn } from "../test-utils.tsx";
import { Domains } from "./Domains.tsx";

const record = (name: string, type: string, data: string): ZoneRecord => ({
  name,
  type,
  ttl: 3600,
  data,
});

const first = [
  record("@", "A", "192.0.2.10"),
  record("@", "MX", "10 mail.example.org."),
  record("www", "CNAME", "example.com."),
];

const bakery = {
  id: "z1",
  projectId: "p1",
  name: "example.com",
  version: 3,
  records: 3,
  state: ZoneState.READY,
  use: ZoneUse.NOT_YET,
  foundServers: ["ns1.old.example"],
  lookedAt: timestampFromDate(new Date("2026-12-25T10:00:00Z")),
};

interface World {
  zones?: MessageInitShape<typeof ZoneSchema>[];
  /** Those that somebody removed. */
  removed?: MessageInitShape<typeof RemovedZoneSchema>[];
  nameServers?: string[];
  oneAddress?: boolean;
  found?: MessageInitShape<typeof FindRecordsResponseSchema>;
  sites?: Pick<
    MessageInitShape<typeof GetZoneResponseSchema>,
    "siteRecords" | "elsewhere" | "mailRecords"
  >;
  /** What a call answers instead, by its name. */
  refuse?: Record<string, (req: never) => ConnectError | undefined>;
}

function show(
  world: World = {},
  { canManage = true, me }: { canManage?: boolean; me?: Parameters<typeof signedIn>[1] } = {},
) {
  const calls = {
    find: vi.fn(),
    create: vi.fn(),
    save: vi.fn(),
    look: vi.fn(),
    remove: vi.fn(),
    back: vi.fn(),
  };
  let zones: Zone[] = (world.zones ?? [bakery]).map((z) => create(ZoneSchema, z));
  let removed = (world.removed ?? []).map((z) => create(RemovedZoneSchema, z));
  const versions = new Map<number, ZoneRecord[]>([
    [2, [record("@", "A", "192.0.2.9")]],
    [3, first],
  ]);
  const refused = (name: string, req: unknown) => {
    const e = world.refuse?.[name]?.(req as never);
    if (e) throw e;
  };
  const transport = createRouterTransport(({ service }) => {
    signedIn(service, me);
    service(ZoneService, {
      listZones: () =>
        create(ListZonesResponseSchema, {
          zones,
          nameServers: world.nameServers ?? ["ns1.host.example", "ns2.host.example"],
          oneAddress: world.oneAddress ?? true,
          removed,
        }),
      findRecords: (req) => {
        calls.find(req);
        refused("find", req);
        return create(FindRecordsResponseSchema, {
          domain: "example.net",
          records: first,
          nameServers: ["ns1.old.example"],
          ...world.found,
        });
      },
      createZone: (req) => {
        calls.create(req);
        refused("create", req);
        const z = create(ZoneSchema, { ...bakery, id: "z2", name: req.name, version: 1 });
        versions.set(1, req.records);
        zones = [...zones, z];
        return create(CreateZoneResponseSchema, { zone: z });
      },
      getZone: ({ zoneId }) => {
        const zone = zones.find((z) => z.id === zoneId);
        return create(GetZoneResponseSchema, {
          zone,
          records: versions.get(zone?.version ?? 0),
          ...world.sites,
        });
      },
      saveRecords: (req) => {
        calls.save(req);
        refused("save", req);
        const version = req.version + 1;
        versions.set(version, req.records);
        zones = zones.map((z) => (z.id === req.zoneId ? create(ZoneSchema, { ...z, version }) : z));
        return create(SaveRecordsResponseSchema, { zone: zones[0] });
      },
      listZoneVersions: () =>
        create(ListZoneVersionsResponseSchema, {
          versions: [
            { number: 3, by: "Olive", records: 3, added: 2, createdAt: bakery.lookedAt },
            { number: 2, by: "Anna", records: 1, removed: 4, of: 1, createdAt: bakery.lookedAt },
          ],
        }),
      getZoneVersion: ({ number }) =>
        create(GetZoneVersionResponseSchema, { records: versions.get(number) }),
      readZoneFile: () =>
        create(ReadZoneFileResponseSchema, {
          records: [first[0] as ZoneRecord, record("shop", "A", "192.0.2.12")],
          leftOut: ["HINFO record of example.com: no"],
        }),
      writeZoneFile: () => create(WriteZoneFileResponseSchema, { file: "$ORIGIN example.com.\n" }),
      lookAtZone: (req) => {
        calls.look(req);
        zones = zones.map((z) => create(ZoneSchema, { ...z, use: ZoneUse.USED }));
        return create(LookAtZoneResponseSchema, { zone: zones[0] });
      },
      removeZone: (req) => {
        calls.remove(req);
        zones = zones.filter((z) => z.id !== req.zoneId);
        return create(RemoveZoneResponseSchema, {});
      },
      putZoneBack: (req) => {
        calls.back(req);
        refused("back", req);
        const z = create(ZoneSchema, { ...bakery, id: "z9" });
        removed = removed.filter((r) => r.id !== req.zoneId);
        zones = [...zones, z];
        return create(PutZoneBackResponseSchema, { zone: z });
      },
    });
  });
  renderWithApi(
    <StepUpProvider>
      <Domains projectId="p1" canManage={canManage} />
    </StepUpProvider>,
    transport,
  );
  return {
    ...calls,
    /** Somebody else saves a version. */
    others: (records: ZoneRecord[]) => {
      versions.set(4, records);
      zones = zones.map((z) => create(ZoneSchema, { ...z, version: 4 }));
    },
  };
}

const click = (name: string | RegExp) => fireEvent.click(screen.getByRole("button", { name }));
const type = (label: string | RegExp, value: string) =>
  fireEvent.change(screen.getByLabelText(label), { target: { value } });

/** The rows of a table: each one's cells, joined. */
async function rows(name: string): Promise<string[]> {
  const table = await screen.findByRole("table", { name });
  return within(table)
    .getAllByRole("row")
    .slice(1)
    .map((r) =>
      [
        r.querySelector("th > span")?.textContent,
        ...[...r.querySelectorAll("td")].slice(0, 2).map((c) => c.textContent),
      ].join(" "),
    );
}

async function open() {
  fireEvent.click(await screen.findByRole("button", { name: "Open example.com" }));
  await screen.findByRole("table", { name: "Records of example.com" });
}

describe("Domains", () => {
  it("says where the name servers are named, when there are none", async () => {
    show({ zones: [], nameServers: [] });
    expect(await screen.findByText("There are no name servers yet")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "settings" })).toHaveAttribute(
      "href",
      "/console/settings",
    );
    expect(screen.queryByRole("button", { name: /Add a domain/ })).not.toBeInTheDocument();
  });

  it("tells customers of a host without name servers that nothing changes", async () => {
    show({ zones: [], nameServers: [] }, { me: { customers: [{ name: "Annas" }] } });
    expect(await screen.findByText(/Your host has no name servers/)).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "settings" })).not.toBeInTheDocument();
  });

  it("adds a domain with the records that it has elsewhere", async () => {
    const calls = show({ zones: [], found: { leftOut: ["SPF record of example.net: old"] } });
    fireEvent.click(await screen.findByRole("button", { name: "Add a domain" }));
    click("Look for its records");
    expect(await screen.findByText(/Enter a domain/)).toBeInTheDocument();
    expect(calls.find).not.toHaveBeenCalled();
    type("Domain", " Example.net ");
    click("Look for its records");
    expect(await screen.findByText(/Its DNS is at/)).toHaveTextContent("ns1.old.example");
    expect(screen.getByText("There may be more")).toBeInTheDocument();
    expect(screen.getByText("SPF record of example.net: old")).toBeInTheDocument();
    expect(await rows("What example.net will have")).toEqual([
      "example.net A 192.0.2.10",
      "example.net MX 10 mail.example.org",
      "www.example.net CNAME example.com",
    ]);
    await expectAccessible();
    // What is found already is not there twice.
    const file = new File(["shop 3600 IN A 192.0.2.12"], "zone.txt");
    file.text = () => Promise.resolve("shop 3600 IN A 192.0.2.12");
    fireEvent.change(screen.getByLabelText("Zone file"), { target: { files: [file] } });
    await screen.findByText("HINFO record of example.com: no");
    click("Leave out MX @");
    click("Add example.net with 3 records");
    expect(await screen.findByRole("heading", { name: "example.net" })).toBeInTheDocument();
    const sent = calls.create.mock.calls[0]?.[0];
    expect(sent.name).toBe("example.net");
    expect(sent.records.map((r: ZoneRecord) => `${r.name} ${r.type}`)).toEqual([
      "@ A",
      "www CNAME",
      "shop A",
    ]);
  });

  it("warns of what breaks a move", async () => {
    show({
      zones: [],
      found: { nameServers: ["amy.ns.cloudflare.com"], registrySigned: true, incomplete: true },
    });
    fireEvent.click(await screen.findByRole("button", { name: "Add a domain" }));
    type("Domain", "example.net");
    click("Look for its records");
    expect(await screen.findByText("This domain is signed (DNSSEC)")).toBeInTheDocument();
    expect(screen.getByText("Its DNS is at Cloudflare")).toBeInTheDocument();
    expect(screen.getByText(/Some questions had no answer/)).toBeInTheDocument();
  });

  it("lets staff add a domain beside somebody else's", async () => {
    const calls = show({
      zones: [],
      refuse: {
        find: (req: { besideOthers: boolean }) =>
          req.besideOthers
            ? undefined
            : new ConnectError("example.net is somebody else's here", Code.FailedPrecondition, {}, [
                {
                  desc: DomainBesideOthersSchema,
                  value: { domain: "example.net", other: "example.net", project: "bert" },
                },
              ]),
      },
    });
    fireEvent.click(await screen.findByRole("button", { name: "Add a domain" }));
    type("Domain", "example.net");
    click("Look for its records");
    fireEvent.click(await screen.findByRole("button", { name: "Add example.net all the same" }));
    fireEvent.click(await screen.findByRole("button", { name: "Add example.net with 3 records" }));
    await waitFor(() => expect(calls.create).toHaveBeenCalled());
    expect(calls.create.mock.calls[0]?.[0].besideOthers).toBe(true);
  });

  it("says what to do at the registrar, and looks again", async () => {
    const calls = show({
      zones: [
        {
          ...bakery,
          registrySigned: true,
          dnssec: { state: DnssecState.WRONG, registry: ["1 13 2 AB"] },
        },
      ],
    });
    await open();
    expect(screen.getByLabelText("Name server 1")).toHaveValue("ns1.host.example");
    expect(screen.getByLabelText("Name server 2")).toHaveValue("ns2.host.example");
    expect(screen.getByText("ns1.old.example")).toBeInTheDocument();
    expect(
      screen.getByText(/registry says that this domain is signed elsewhere/),
    ).toBeInTheDocument();
    expect(screen.getByText("Not used yet")).toBeInTheDocument();
    await expectAccessible();
    click("Look again");
    expect(await screen.findByText("This domain leads here")).toBeInTheDocument();
    expect(calls.look.mock.calls[0]?.[0].zoneId).toBe("z1");
    expect(screen.queryByLabelText("Name server 1")).not.toBeInTheDocument();
  });

  it.each([
    [{ name: "example.de" }, true, true],
    [{ name: "example.de" }, false, false],
    [{ name: "example.com" }, true, false],
  ])("warns that .de wants two addresses: %j, one address %s", async (zone, oneAddress, warns) => {
    show({ zones: [{ ...bakery, ...zone }], oneAddress });
    fireEvent.click(await screen.findByRole("button", { name: `Open ${zone.name}` }));
    await screen.findByLabelText("Name server 1");
    expect(screen.queryAllByText(/registry of .de does not take/)).toHaveLength(warns ? 1 : 0);
  });

  it("collects changes and saves them together", async () => {
    const calls = show();
    await open();
    click("Add a record");
    const dialog = await screen.findByRole("dialog", { name: "Add a record" });
    fireEvent.click(within(dialog).getByRole("button", { name: "Add" }));
    expect(await within(dialog).findByText("This is needed.")).toBeInTheDocument();
    type("Name", "shop.example.com");
    expect(within(dialog).getByText(/The record is for shop.example.com\./)).toBeInTheDocument();
    type("IPv4 address", "192.0.2.12");
    fireEvent.click(within(dialog).getByRole("button", { name: "Add" }));
    click("Change MX example.com");
    expect(await screen.findByLabelText("Mail server")).toHaveValue("mail.example.org");
    type("Priority", "20");
    fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Change" }));
    click("Remove CNAME www.example.com");
    expect(screen.getByText("3 changes are not saved yet")).toBeInTheDocument();
    click("Undo the change of CNAME www.example.com");
    expect(screen.getByText("2 changes are not saved yet")).toBeInTheDocument();
    click("Remove A example.com");
    expect(calls.save).not.toHaveBeenCalled();
    click("Save");
    await waitFor(() => expect(screen.queryByText(/not saved yet/)).not.toBeInTheDocument());
    const sent = calls.save.mock.calls[0]?.[0];
    expect(sent.version).toBe(3);
    expect(sent.records.map((r: ZoneRecord) => `${r.name} ${r.type} ${r.data}`)).toEqual([
      "@ MX 20 mail.example.org",
      "www CNAME example.com.",
      "shop A 192.0.2.12",
    ]);
    expect(await rows("Records of example.com")).toHaveLength(3);
  });

  it("shows what sites have by themselves, and leads a name to its site", async () => {
    const calls = show({
      sites: {
        siteRecords: [
          { record: record("shop", "A", "192.0.2.10"), site: "shop", project: "anna" },
          { record: record("theirs", "A", "192.0.2.10") },
        ],
        elsewhere: [{ name: "@", site: "main" }, { name: "sub.cloud" }],
        mailRecords: [record("_dmarc", "TXT", "v=DMARC1; p=none")],
      },
    });
    await open();
    expect(screen.getByRole("list", { name: "Records added for mail" })).toHaveTextContent(
      "_dmarc.example.comTXT v=DMARC1; p=none",
    );
    const added = screen.getByRole("list", { name: "Records added for sites" });
    expect(
      within(added)
        .getAllByRole("listitem")
        .map((l) => l.textContent),
    ).toEqual([
      "shop.example.comA 192.0.2.10for the site shop of anna",
      "theirs.example.comA 192.0.2.10for a site of somebody else",
    ]);
    // The other has name servers of its own, which no button here changes.
    const away = screen.getByRole("list", { name: "Names that lead elsewhere" });
    expect(within(away).getAllByRole("listitem")).toHaveLength(1);
    await expectAccessible();
    click("Lead example.com here");
    expect(screen.queryByRole("list", { name: "Names that lead elsewhere" })).toBeNull();
    expect(screen.getByText("1 change is not saved yet")).toBeInTheDocument();
    click("Save");
    await waitFor(() => expect(calls.save).toHaveBeenCalled());
    expect(calls.save.mock.calls[0]?.[0].records.map((r: ZoneRecord) => r.type)).toEqual([
      "MX",
      "CNAME",
    ]);
  });

  it("shows what is wrong at the record", async () => {
    show({
      refuse: {
        save: () =>
          new ConnectError(
            "A record of example.com: it must be an IPv4 address",
            Code.InvalidArgument,
            {},
            [
              {
                desc: RecordProblemsSchema,
                value: { problems: [{ index: 1, message: "it must be an IPv4 address" }] },
              },
            ],
          ),
      },
    });
    await open();
    click("Remove A example.com");
    click("Add a record");
    type("IPv4 address", "nonsense");
    fireEvent.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "Add" }));
    click("Save");
    // The second of those that are sent: the removed one is not among them.
    const row = (await screen.findByText("it must be an IPv4 address")).closest("tr");
    expect(row).toHaveTextContent("www.example.com");
    expect(screen.getByText("2 changes are not saved yet")).toBeInTheDocument();
  });

  it("does not undo what somebody else saved", async () => {
    let others: () => void = () => {};
    const calls = show({
      refuse: {
        save: () => {
          others();
          return new ConnectError("somebody else changed this zone meanwhile", Code.Aborted);
        },
      },
    });
    others = () => calls.others([record("@", "A", "192.0.2.77")]);
    await open();
    click("Remove A example.com");
    click("Save");
    expect(await screen.findByText(/Somebody else changed this domain/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();
    click("Show the newest");
    await waitFor(async () =>
      expect(await rows("Records of example.com")).toEqual(["example.com A 192.0.2.77"]),
    );
    expect(screen.queryByText(/not saved yet/)).not.toBeInTheDocument();
  });

  it("puts a template's records among the changes", async () => {
    show();
    await open();
    click("Templates");
    fireEvent.click(await screen.findByRole("radio", { name: "This domain sends no mail" }));
    const list = (name: string) =>
      within(screen.getByRole("list", { name })).getAllByRole("listitem").length;
    expect([list("Added"), list("Taken away")]).toEqual([4, 1]);
    fireEvent.click(screen.getByRole("radio", { name: "Mail at Microsoft 365" }));
    expect(screen.getByRole("button", { name: "Add to the changes" })).toBeDisabled();
    type("MX name from Microsoft", "example-com.mail.protection.outlook.com");
    await expectAccessible();
    click("Add to the changes");
    expect(await screen.findByText("4 changes are not saved yet")).toBeInTheDocument();
    click("Drop them");
    expect(await rows("Records of example.com")).toHaveLength(3);
  });

  it("compares versions and brings one back", async () => {
    const calls = show();
    await open();
    click("History");
    fireEvent.click(await screen.findByRole("button", { name: "Compare version 2" }));
    expect(screen.getByText("Brought back version 1, 4 taken away, 1 record then.")).toBeVisible();
    const comes = await screen.findByRole("list", { name: "It has, and the newest does not" });
    expect(comes).toHaveTextContent("example.com A 192.0.2.9");
    await expectAccessible();
    click("Bring version 2 back");
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(calls.save.mock.calls[0]?.[0]).toMatchObject({ version: 3, of: 2 });
    expect(await rows("Records of example.com")).toEqual(["example.com A 192.0.2.9"]);
  });

  it("removes a domain, with a warning if it leads here", async () => {
    const calls = show({ zones: [{ ...bakery, use: ZoneUse.USED }] });
    await open();
    expect(screen.getByText("example.com leads here.")).toBeInTheDocument();
    click("Remove…");
    click("Remove example.com");
    expect(await screen.findByText("No domains yet")).toBeInTheDocument();
    expect(calls.remove).toHaveBeenCalledOnce();
  });

  it("puts a removed domain back with its records", async () => {
    const removed = [
      { id: "old", name: "example.com", records: 3, removedAt: bakery.lookedAt },
      { id: "older", name: "example.net", records: 1, removedAt: bakery.lookedAt },
    ];
    let taken = true;
    const calls = show({
      zones: [],
      removed,
      refuse: {
        back: () =>
          taken ? new ConnectError("somebody else has it", Code.FailedPrecondition) : undefined,
      },
    });
    const list = await screen.findByRole("list", { name: "Removed in the last 30 days" });
    const items = within(list).getAllByRole("listitem");
    expect(items[0]).toHaveTextContent(/^example\.com · 3 records, removed on /);
    expect(items[1]).toHaveTextContent(/^example\.net · 1 record, removed on /);
    await expectAccessible();
    click("Put example.com back");
    expect(await screen.findByText(/somebody else has it/i)).toBeInTheDocument();
    taken = false;
    click("Put example.com back");
    await screen.findByRole("table", { name: "Records of example.com" });
    expect(calls.back).toHaveBeenLastCalledWith(expect.objectContaining({ zoneId: "old" }));
  });

  it("shows removed domains only to those who can put them back", async () => {
    show(
      { removed: [{ id: "old", name: "example.net", records: 3, removedAt: bakery.lookedAt }] },
      { canManage: false },
    );
    await screen.findByRole("list", { name: "Domains" });
    expect(screen.queryByText("Removed in the last 30 days")).not.toBeInTheDocument();
  });

  it("does not remove a domain that the registry says is signed", async () => {
    show({
      zones: [
        {
          ...bakery,
          use: ZoneUse.USED,
          registrySigned: true,
          dnssec: { state: DnssecState.PROTECTED, ds: "1 13 2 AB", registry: ["1 13 2 AB"] },
        },
      ],
    });
    expect(await screen.findByText("DNSSEC")).toBeInTheDocument();
    await open();
    expect(screen.getByText(/Turn that off first/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Remove…" })).toBeNull();
  });

  it("shows readers the records, and no way to change them", async () => {
    show({}, { canManage: false });
    await open();
    for (const name of [/Add a record/, /^Change/, /^Remove/, "Look again", "Templates"]) {
      expect(screen.queryByRole("button", { name })).not.toBeInTheDocument();
    }
    click("History");
    fireEvent.click(await screen.findByRole("button", { name: "Compare version 2" }));
    await screen.findByRole("list", { name: "It has, and the newest does not" });
    expect(screen.queryByRole("button", { name: /Bring version/ })).not.toBeInTheDocument();
  });
});
