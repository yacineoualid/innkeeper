// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  AiProvider,
  AiService,
  AuthService,
  BackupService,
  BackupState,
  BackupTarget,
  BringService,
  CheckResult,
  GetNameServersResponseSchema,
  GetOwnBackupResponseSchema,
  HostingModel,
  HostingService,
  NameServerService,
  Nameservers,
  NewSiteDomainSchema,
  PlanService,
  Profile,
  Purpose,
  type SaveSetupRequest,
  type SetupAnswersSchema,
  SetupSchema,
  SetupService,
  SetupStep,
  SiteAddressService,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { Permission } from "../../lib/session.ts";
import { StepUpProvider } from "../StepUp.tsx";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { Settings } from "./Settings.tsx";

const GiB = 1024n ** 3n;
const at = timestampFromDate(new Date("2026-12-23T02:00:00Z"));
const no = (why: string) => new ConnectError(why, Code.FailedPrecondition);

type Answers = Exclude<MessageInitShape<typeof SetupAnswersSchema>, { $typeName: unknown }>;
type Names = Exclude<MessageInitShape<typeof GetNameServersResponseSchema>, { $typeName: unknown }>;
type NewSites = MessageInitShape<typeof NewSiteDomainSchema>;
type Own = Exclude<MessageInitShape<typeof GetOwnBackupResponseSchema>, { $typeName: unknown }>;

const copy = { id: "c1", name: "ns.backup.example", addresses: ["198.51.100.20"] };
const key = {
  name: "innkeeper-abc",
  algorithm: "hmac-sha256",
  secret: "c2VjcmV0",
  addresses: ["192.0.2.10"],
};
const records = [
  { name: "*.sites.example.com", type: "A", value: "192.0.2.10" },
  { name: "*.sites.example.com", type: "AAAA", value: "2001:db8::10" },
];

/** A made-up server that keeps what it is told. */
function show({
  profile = Profile.PERSONAL_SHARED,
  features = ["customers", "multi_server"],
  finished = true,
  permissions = [
    Permission.SettingsRead,
    Permission.SettingsManage,
    Permission.RecoveryKit,
    Permission.NodesRead,
  ] as string[],
  answers = {},
  names = {},
  newSites = {},
  own = {},
  sameDisk = false,
  plans = [],
  refuse,
  emailStatus,
}: {
  profile?: Profile;
  features?: string[];
  finished?: boolean;
  permissions?: string[];
  answers?: Answers;
  names?: Names;
  newSites?: NewSites;
  own?: Own;
  sameDisk?: boolean;
  plans?: string[];
  /** What it says to the next thing that it is told. */
  refuse?: string;
  emailStatus?: MessageInitShape<typeof SetupSchema>["emailStatus"];
} = {}) {
  const calls: unknown[] = [];
  let setup = create(SetupSchema, {
    profile,
    finishedAt: finished ? at : undefined,
    answers: {
      purpose: Purpose.OWN,
      hostingModel: HostingModel.SHARED,
      identity: { hostname: "host1.example.com", panelDomain: "panel.example.com" },
      ai: { provider: AiProvider.NONE },
      ...answers,
    },
    emailStatus,
  });
  const now = {
    names: create(GetNameServersResponseSchema, names),
    newSites: create(NewSiteDomainSchema, newSites),
    own: create(GetOwnBackupResponseSchema, own),
    bring: true,
  };
  let no1 = refuse;
  const told = (what: unknown) => {
    calls.push(what);
    if (!no1) return {};
    const why = no1;
    no1 = undefined;
    throw no(why);
  };
  const view = renderWithApi(
    <StepUpProvider>
      <Settings />
    </StepUpProvider>,
    createRouterTransport(({ service }) => {
      service(AuthService, {
        getCurrentUser: () => ({ user: { id: "ada" }, role: "owner", permissions }),
      });
      service(SetupService, {
        getInstallation: () => ({ profile, setupFinished: finished, features }),
        getSetup: () => ({ setup }),
        saveSetup: (r) => {
          told(r);
          setup = create(SetupSchema, { ...setup, answers: r.answers });
          return {};
        },
        letCustomersIn: (r) => told(`in ${r.letIn}`),
        sellFromHere: (r) => told(`sell ${r.sell}`),
        sendTestEmail: () => ({ ...told("test"), address: "olive@example.org" }),
        checkEmail: () => ({
          checks: [
            { id: "p", result: CheckResult.FAILURE, message: "Port 25 is closed.", fix: "Ask." },
          ],
        }),
      });
      service(PlanService, {
        listPlans: () => ({ plans: plans.map((name) => ({ id: name, name })) }),
        createPlan: (r) => told(`plan ${r.name}`),
        readProjectLimits: () => ({ limits: {} }),
      });
      service(HostingService, {
        listAccounts: () => ({
          servers: [{ id: "n1", name: "host1", memoryBytes: 8n * GiB }, { id: "n2" }],
          accounts: (
            [
              ["whole", "n1", "", 8n],
              ["part", "n1", "", 1n],
              ["planned", "n1", "p", 8n],
              ["unknown", "n2", "", 8n],
            ] as const
          ).map(([name, nodeId, planId, gib]) => ({
            id: name,
            name,
            nodeId,
            planId,
            limits: { cpuPercent: 200, memoryBytes: gib * GiB, processes: 100 },
          })),
        }),
      });
      service(NameServerService, {
        getNameServers: () => now.names,
        setServerAddresses: (r) => {
          told([r.nodeId, r.publicIpv4]);
          return {};
        },
        addCopy: (r) => {
          told([r.name, ...r.addresses]);
          now.names = create(GetNameServersResponseSchema, { ...names, copies: [copy] });
          return { copy, key };
        },
        showCopyKey: () => ({ key }),
        removeCopy: (r) => {
          told(["remove", r.id]);
          now.names = create(GetNameServersResponseSchema, names);
          return {};
        },
      });
      service(SiteAddressService, {
        getNewSiteDomain: () => ({ domain: now.newSites }),
        setNewSiteDomain: (r) => {
          told(r.domain);
          now.newSites = create(NewSiteDomainSchema, r.domain ? { domain: r.domain, records } : {});
          return {};
        },
        lookAtNewSiteDomain: () => {
          now.newSites = create(NewSiteDomainSchema, { ...now.newSites, leadsHere: true });
          return {};
        },
      });
      service(BringService, {
        readBringSettings: () => ({ customers: now.bring }),
        setBringSettings: (r) => {
          now.bring = r.customers;
          return {};
        },
      });
      service(BackupService, {
        getBackupPlace: () => ({ place: { name: "/srv/backups", sameDisk } }),
        getOwnBackup: () => now.own,
        startOwnBackup: () => {
          const backup = { id: "b2", state: BackupState.WAITING, createdAt: at };
          now.own = create(GetOwnBackupResponseSchema, { ...own, backups: [backup] });
          return { backup };
        },
        getRecoveryKit: () => {
          told("kit");
          now.own = create(GetOwnBackupResponseSchema, {
            ...own,
            kitTakenAt: at,
            kitTakenBy: "Olive Owner",
            kitOutdated: false,
          });
          return { fileName: "kit.txt", content: "THE KIT" };
        },
      });
      service(AiService, { getAi: () => ({ ai: { provider: AiProvider.MISTRAL } }) });
    }),
  );
  return { calls, ...view };
}

/** One of the sentences, by its name. */
async function rule(name: string) {
  const title = await screen.findByRole("heading", { name, level: 3 });
  return within(title.closest("li") as HTMLElement);
}
const click = async (name: string | RegExp) =>
  fireEvent.click(await screen.findByRole("button", { name }));
const type = (label: string, value: string) =>
  fireEvent.change(screen.getByLabelText(label), { target: { value } });
/** Opens the window of a setting, with its form. */
async function change(name: string, label = "Change…") {
  await click(`${label} ${name}`);
  return within(await screen.findByRole("form", { name }));
}
const gone = () => waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());

afterEach(() => vi.restoreAllMocks());

describe("Settings", () => {
  it("says what holds, in four groups, and whoever only reads changes nothing", async () => {
    const { container } = show({ permissions: [Permission.SettingsRead] });
    expect((await screen.findAllByRole("heading", { level: 2 })).map((h) => h.textContent)).toEqual(
      ["This installation", "Email", "Backups", "AI"],
    );
    const purpose = await rule("What it is for");
    expect(purpose.getByText("Your sites and those of others, without bills")).toBeVisible();
    expect(
      await purpose.findByText(
        /^There are pages for customers who sign in here and more servers, and none for/,
      ),
    ).toBeVisible();
    expect((await rule("The panel")).getByText("panel.example.com")).toBeVisible();
    expect(screen.getByText(/^Its name is host1.example.com/)).toBeVisible();
    expect(screen.queryByRole("button")).toBeNull();
    expect(screen.queryByRole("switch")).toBeNull();
    await expectAccessible(container);
  });

  it("finds a setting by other words for it, and says what is set elsewhere", async () => {
    show({
      answers: { backups: { target: BackupTarget.LOCAL, localPath: "/srv/backups" } },
      permissions: [Permission.SettingsRead, Permission.NodesRead],
    });
    await rule("What this server sends");
    type("Find a setting", "smtp");
    expect(screen.getAllByRole("heading", { level: 3 }).map((h) => h.textContent)).toEqual([
      "What this server sends",
      "The mail of your projects",
    ]);
    expect(screen.queryByText("On other pages")).toBeNull();
    // What is said of it now counts, too.
    type("Find a setting", "srv/backups");
    expect(screen.getAllByRole("heading", { level: 3 }).map((h) => h.textContent)).toEqual([
      "Where they go",
    ]);
    type("Find a setting", "port 25");
    const others = within(screen.getByRole("list", { name: "On other pages" }));
    expect(others.getByRole("link")).toHaveTextContent("Ports, and who gets in");
    expect(screen.getByRole("status")).toHaveTextContent("1 setting, and 1 on other pages");
    await expectAccessible();
    type("Find a setting", "unicorn");
    expect(screen.getByText(/^No setting is called like that/)).toBeVisible();
  });

  it("leads to the setup while that is not finished", async () => {
    show({ finished: false });
    expect(await screen.findByRole("link", { name: "Continue setup" })).toBeVisible();
  });

  it("saves one answer, and leaves the others as they were", async () => {
    const { calls } = show();
    const form = await change("Whose model is asked", "Choose one…");
    fireEvent.change(form.getByLabelText("AI provider"), {
      target: { value: String(AiProvider.ANTHROPIC) },
    });
    fireEvent.change(form.getByLabelText("API key"), { target: { value: "sk-2" } });
    await expectAccessible();
    await click("Save");
    await gone();
    const req = calls[0] as SaveSetupRequest;
    expect(req.answers?.ai?.provider).toBe(AiProvider.ANTHROPIC);
    expect(req.secrets?.aiKey).toBe("sk-2");
    // It marks no question of the setup, and adds no answer that nobody gave.
    expect(req.step).toBe(SetupStep.UNSPECIFIED);
    expect(req.answers?.roles).toEqual([]);
    expect((await rule("Whose model is asked")).getByText(/^One of Anthropic/)).toBeVisible();
  });

  it("says how the panel gets another address", async () => {
    show({ answers: { identity: { panelDomain: "192-0-2-1.sslip.io" } } });
    expect(
      (await rule("The panel")).getByText(/^A name of the free service sslip.io/),
    ).toBeVisible();
    await click("Give it one of yours…");
    expect(screen.getByLabelText("Command for the address")).toHaveValue(
      "sudo bash install.sh --domain panel.example.com",
    );
    await expectAccessible();
  });
});

describe("what the installation is for", () => {
  it("makes the plans that are not there, then lets customers in", async () => {
    const { calls } = show({
      profile: Profile.PERSONAL_SERVER,
      features: [],
      plans: ["Small"],
    });
    await click("Let customers in…");
    expect(screen.getByText(/^Nothing is turned off, and your projects stay/)).toBeVisible();
    await expectAccessible();
    await click("Let customers in");
    await waitFor(() => expect(calls).toEqual(["plan Medium", "plan Large", "in true"]));
  });

  it("shows the projects that may use the whole server, and offers them limits", async () => {
    show();
    const list = within(
      await screen.findByRole("list", { name: "Projects that may use the whole server" }),
    );
    expect(list.getAllByRole("listitem")).toHaveLength(1);
    await click("Limits of whole");
    expect(await screen.findByRole("form", { name: "Limits of whole" })).toBeVisible();
  });

  it("goes back, unless there are customers", async () => {
    const { calls } = show({ refuse: "remove the customers first: there are 2" });
    await click("Back to a personal server…");
    await click("Go back");
    expect(await screen.findByText("Remove the customers first: there are 2.")).toBeVisible();
    expect(calls).toEqual(["in false"]);
  });

  it("begins to sell, and stops unless somebody has a product", async () => {
    const begins = show();
    await click("Sell from this server…");
    expect(screen.getByText(/nobody pays anything by this/)).toBeVisible();
    await click("Sell from this server");
    await waitFor(() => expect(begins.calls).toEqual(["sell true"]));
    begins.unmount();
    const ends = show({
      profile: Profile.COMMERCIAL_SHARED,
      refuse: "customers have products (2): end them first",
    });
    expect(screen.queryByRole("button", { name: /personal server|customers in/ })).toBeNull();
    await click("Stop selling…");
    await click("Stop selling");
    expect(await screen.findByText("Customers have products (2): end them first.")).toBeVisible();
    expect(ends.calls).toEqual(["sell false"]);
  });
});

const ownNames = {
  identity: {
    nameservers: Nameservers.OWN,
    nameserverNames: ["ns1.host.example", "ns2.host.example"],
  },
};
const main = { nodeId: "n1", name: "main", online: true, inSetup: true, publicIpv4: "192.0.2.10" };
const alone = {
  names: ownNames.identity.nameserverNames.map((name) => ({
    name,
    nodeId: "n1",
    nodeName: "main",
    addresses: ["192.0.2.10"],
    found: ["192.0.2.10"],
    leadsThere: true,
  })),
  servers: [main],
  oneAddress: true,
};

describe("name servers", () => {
  it("says that domains have their DNS elsewhere, until somebody says otherwise", async () => {
    const { calls } = show();
    expect(
      (await rule("Name servers")).getByText("Your domains have their DNS elsewhere"),
    ).toBeVisible();
    expect(screen.queryByText("Name servers elsewhere")).toBeNull();
    const form = await change("Name servers");
    fireEvent.click(form.getByRole("radio", { name: /This installation/ }));
    expect(form.getByLabelText("Name servers")).toHaveValue("ns1.example.com, ns2.example.com");
    await click("Save");
    await gone();
    expect((calls[0] as SaveSetupRequest).answers?.identity?.nameserverNames).toEqual([
      "ns1.example.com",
      "ns2.example.com",
    ]);
  });

  it("says that one server goes by all names", async () => {
    show({ answers: ownNames, names: alone });
    const names = await rule("Name servers");
    expect(names.getByText("ns1.host.example and ns2.host.example")).toBeVisible();
    expect(await names.findByText("All names lead to one server")).toBeVisible();
    expect(names.getByText(/^Both lead to main\./)).toBeVisible();
    await expectAccessible();
  });

  it("says what to enter for a name, and takes a server's address", async () => {
    const { calls } = show({
      answers: ownNames,
      names: {
        names: [
          ...alone.names.slice(0, 1),
          {
            name: "ns2.host.example",
            nodeName: "second",
            addresses: ["198.51.100.7"],
            found: ["192.0.2.10"],
          },
          { name: "ns3.host.example", addresses: ["198.51.100.7"] },
        ],
        servers: [
          main,
          { nodeId: "n2", name: "second", publicIpv4: "198.51.100.7", online: true },
          { nodeId: "n3", name: "third", nameless: true },
        ],
      },
      refuse: '"nowhere" is not an IPv4 address',
    });
    const wrong = within(await screen.findByRole("list", { name: "Names that do not lead there" }));
    expect(wrong.getAllByRole("listitem")).toHaveLength(2);
    expect(wrong.getByText(/^It leads to 192.0.2.10 now. Enter 198.51.100.7 for it/)).toBeVisible();
    expect(wrong.getByText("Not found")).toBeVisible();
    expect(
      (await rule("Addresses of third")).getByText(
        /^It does not answer now\. It has no address that others can reach/,
      ),
    ).toBeVisible();
    await expectAccessible();
    await change("Addresses of second");
    expect(screen.getByLabelText("IPv4 address")).toHaveValue("198.51.100.7");
    type("IPv4 address", "nowhere");
    await click("Save");
    expect(await screen.findByText(/"nowhere" is not an IPv4 address/)).toBeVisible();
    type("IPv4 address", "203.0.113.9");
    await click("Save");
    await gone();
    expect(calls).toEqual([
      ["n2", "nowhere"],
      ["n2", "203.0.113.9"],
    ]);
  });

  it("adds one elsewhere, shows its key, and removes it", async () => {
    const { calls } = show({ answers: ownNames, names: alone });
    await rule("Name servers elsewhere");
    await click("Add one…");
    type("Its name", "ns.backup.example");
    type("Its addresses", "198.51.100.20, 2001:db8::20");
    await click("Add it and make a key");
    expect(await screen.findByLabelText("Secret")).toHaveValue("c2VjcmV0");
    expect(screen.getByLabelText("Copy from")).toHaveValue("192.0.2.10");
    await expectAccessible();
    await click("Done");
    await click("Show the key… ns.backup.example");
    expect(await screen.findByLabelText("Name of the key")).toHaveValue("innkeeper-abc");
    await click("Done");
    await click("Remove… ns.backup.example");
    await click("Remove ns.backup.example");
    await waitFor(() => expect(screen.queryByText("ns.backup.example")).toBeNull());
    expect(calls).toEqual([
      ["ns.backup.example", "198.51.100.20", "2001:db8::20"],
      ["remove", "c1"],
    ]);
  });
});

describe("new sites", () => {
  it("takes a domain, says what its DNS needs, and looks until it leads here", async () => {
    const { calls } = show({ refuse: "not yours" });
    await change("New sites", "Use a domain of yours…");
    type("Domain", "co.uk");
    await click("Save");
    expect(await screen.findByText("Not yours.")).toBeVisible();
    type("Domain", "sites.example.com");
    await click("Save");
    await gone();
    const sites = await rule("New sites");
    expect(sites.getByText(/which does not lead here yet$/)).toBeVisible();
    const list = within(sites.getByRole("list", { name: "Records to enter" }));
    expect(list.getAllByRole("listitem").map((l) => l.textContent)).toEqual([
      "*.sites.example.com A 192.0.2.10",
      "*.sites.example.com AAAA 2001:db8::10",
    ]);
    await expectAccessible();
    await click("Look again");
    expect(await sites.findByText("Get a name below sites.example.com")).toBeVisible();
    expect(sites.queryByRole("list")).toBeNull();
    // And back to none.
    await change("New sites");
    type("Domain", "");
    await click("Save");
    expect(await sites.findByText("Get a name at sslip.io")).toBeVisible();
    expect(calls).toEqual(["co.uk", "sites.example.com", ""]);
  });

  it("says where it leads instead, and how certificates come", async () => {
    show({
      newSites: {
        domain: "sites.example.com",
        found: ["198.51.100.1"],
        problem: "the lookup failed: timeout",
        records,
        sites: 1,
      },
    });
    const sites = await rule("New sites");
    expect(await sites.findByText(/^It leads to 198.51.100.1 now\. Enter these/)).toBeVisible();
    expect(sites.getByText("The lookup failed: timeout.")).toBeVisible();
    expect(sites.getByText(/One has an address there\. Each gets a certificate/)).toBeVisible();
  });

  it("lets the host say who brings sites here", async () => {
    show();
    const bring = await rule("Customers bring their own sites");
    const on = await bring.findByRole("switch", { name: "Customers bring their own sites" });
    fireEvent.click(on);
    expect(await bring.findByText("You do it for them")).toBeVisible();
    fireEvent.click(on);
    expect(await bring.findByText(/^They can, with the backup/)).toBeVisible();
  });

  it("asks nothing about customers where there are none", async () => {
    show({ profile: Profile.PERSONAL_SERVER, features: [] });
    await rule("New sites");
    expect(screen.queryByText("Customers bring their own sites")).toBeNull();
  });
});

describe("email", () => {
  it("adds a relay, and sends a test email", async () => {
    const { calls, container } = show();
    expect((await rule("What this server sends")).getByText(/^Goes nowhere/)).toBeVisible();
    expect(screen.queryByRole("button", { name: "Send a test email" })).toBeNull();
    // Without a relay, the projects' mail has no other way.
    expect(screen.queryByRole("button", { name: "Change… The mail of your projects" })).toBeNull();
    await change("What this server sends", "Set it up…");
    type("Relay", "smtp.example.com");
    type("Port", "2525");
    type("Emails are from", "panel@example.com");
    expect(screen.queryByLabelText("Password")).toBeNull();
    type("User name", "panel");
    type("Password", "s3cret");
    await expectAccessible();
    await click("Save");
    await gone();
    const req = calls[0] as SaveSetupRequest;
    expect(req.answers?.email).toMatchObject({
      host: "smtp.example.com",
      port: 2525,
      sender: "panel@example.com",
      user: "panel",
    });
    expect(req.secrets?.smtpPassword).toBe("s3cret");
    expect(container).not.toHaveTextContent("s3cret");
    const relay = await rule("What this server sends");
    expect(relay.getByText("Goes through smtp.example.com")).toBeVisible();
    await click("Send a test email");
    expect(await relay.findByText(/The relay took an email to olive@example.org/)).toBeVisible();

    // Now the projects' mail can take the same way.
    await change("The mail of your projects");
    expect(screen.queryByLabelText("What SPF needs")).toBeNull();
    fireEvent.click(screen.getByLabelText("The projects' mail goes through it, too"));
    type("What SPF needs", "include:relay.example.com");
    await click("Save");
    await gone();
    expect(
      (await rule("The mail of your projects")).getByText("Goes through smtp.example.com, too"),
    ).toBeVisible();
    expect((calls[2] as SaveSetupRequest).answers?.email).toMatchObject({
      host: "smtp.example.com",
      projects: true,
      spf: "include:relay.example.com",
    });
  });

  it("says why an email did not go out", async () => {
    show({
      answers: { email: { host: "smtp.example.com" } },
      emailStatus: { problem: "Nothing listens at smtp.example.com:587.", failedAt: at },
      refuse: "smtp.example.com refused the address: 550 no",
    });
    const relay = await rule("What this server sends");
    expect(relay.getByText(/^An email could not be sent .*Nothing listens/)).toBeVisible();
    await click("Send a test email");
    expect(await relay.findByText(/refused the address: 550 no/)).toBeVisible();
  });

  it("looks whether mail would arrive without a relay", async () => {
    show();
    await click("Would it arrive?");
    await click("Run the checks");
    const checks = await screen.findByRole("list", { name: "Email health checks" });
    expect(checks).toHaveTextContent("Port 25 is closed.Ask.");
    await expectAccessible();
  });

  it("takes the address of a watchdog", async () => {
    const { calls } = show();
    expect((await rule("If this server is off")).getByText("Nobody hears of it")).toBeVisible();
    await change("If this server is off", "Set it up…");
    type("Watchdog", "https://hc.example/ping/1");
    await click("Save");
    await gone();
    expect((calls[0] as SaveSetupRequest).answers?.watchdogUrl).toBe("https://hc.example/ping/1");
    expect((await rule("If this server is off")).getByText("hc.example tells you")).toBeVisible();
  });
});

describe("backups", () => {
  const local = {
    backups: { target: BackupTarget.LOCAL, localPath: "/srv/backups", keep: { days: 7, weeks: 4 } },
  };
  const place = { name: "/srv/backups" };
  const done = { id: "b1", state: BackupState.SUCCEEDED, startedAt: at, endedAt: at };

  it("chooses a place, which the server tries", async () => {
    const { calls } = show({ refuse: "backups: this place cannot be used: no such bucket" });
    expect((await rule("Where they go")).getByText("Nowhere: nothing is backed up")).toBeVisible();
    expect(screen.queryByText("How long they stay")).toBeNull();
    expect((await rule("Innkeeper itself")).getByText("Not backed up")).toBeVisible();
    await change("Where they go", "Choose a place…");
    fireEvent.click(screen.getByRole("radio", { name: "A directory on this server" }));
    type("Directory", "/srv/backups");
    await click("Save");
    expect(await screen.findByText(/no such bucket/)).toBeVisible();
    await click("Save");
    await gone();
    expect((calls[1] as SaveSetupRequest).answers?.backups).toMatchObject({
      target: BackupTarget.LOCAL,
      localPath: "/srv/backups",
      keep: { days: 7, weeks: 4, months: 6 },
    });
    expect(
      (await rule("Where they go")).getByText("Into /srv/backups, on this server"),
    ).toBeVisible();
  });

  it("says what a place does not protect from, and changes how long backups stay", async () => {
    const { calls } = show({ answers: local, sameDisk: true });
    expect(
      await (await rule("Where they go")).findByText(/on the same disk as the projects/),
    ).toBeVisible();
    await change("How long they stay");
    type("Then one a month, months", "12");
    await click("Save");
    await gone();
    expect((calls[0] as SaveSetupRequest).answers?.backups?.keep).toMatchObject({
      days: 7,
      weeks: 4,
      months: 12,
    });
  });

  it("gives an owner the recovery kit", async () => {
    const files: Blob[] = [];
    URL.createObjectURL = vi.fn((b: Blob) => {
      files.push(b);
      return "blob:kit";
    });
    URL.revokeObjectURL = vi.fn();
    vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(() => undefined);
    const { container } = show({
      answers: local,
      own: { place, backups: [done], nextAt: at, storedBytes: 4096n },
      refuse: "the bucket's secret key is missing",
    });
    const kit = await rule("The key to all of it");
    expect(kit.getByText("Nobody has the recovery kit yet")).toBeVisible();
    expect(
      (await rule("Innkeeper itself")).getByText(/They take 4.0 KiB there\. The next one is due/),
    ).toBeVisible();
    await expectAccessible(container);
    await click("Download the recovery kit");
    expect(await kit.findByText(/bucket's secret key is missing/i)).toBeVisible();
    await click("Download the recovery kit");
    expect(await kit.findByText(/^Keep it away from this server/)).toBeVisible();
    expect(files[0]?.size).toBe("THE KIT".length);
    expect(await kit.findByText(/^Olive Owner has the recovery kit since/)).toBeVisible();
    expect(kit.getByRole("button", { name: "Get it again" })).toBeVisible();
    // The page does not show the key.
    expect(container).not.toHaveTextContent("THE KIT");
  });

  it("backs Innkeeper up now, and says that a kit is outdated", async () => {
    show({
      answers: local,
      permissions: [Permission.SettingsRead, Permission.SettingsManage],
      own: {
        place,
        backups: [{ ...done, state: BackupState.FAILED, problem: "The disk is full." }],
        kitTakenAt: at,
        kitOutdated: true,
      },
    });
    const kit = await rule("The key to all of it");
    expect(kit.getByText(/^Backups go to another place now/)).toBeVisible();
    expect(kit.getByText(/Only an owner can download it\.$/)).toBeVisible();
    expect(kit.queryByRole("button")).toBeNull();
    const own = await rule("Innkeeper itself");
    expect(own.getByText(/^The last backup failed/)).toBeVisible();
    expect(own.getByText("The disk is full.")).toBeVisible();
    await click("Back it up now");
    expect(await own.findByText("Is backed up in a moment")).toBeVisible();
    expect(own.getByRole("button")).toBeDisabled();
  });
});
