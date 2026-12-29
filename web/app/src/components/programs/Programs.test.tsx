// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  Level,
  ListProgramsResponseSchema,
  ProgramOfOthersSchema,
  ProgramService,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { isIdle, readNetworks, troubles, whatItMay } from "../../lib/programs.ts";
import { StepUpProvider } from "../StepUp.tsx";
import { renderWithApi } from "../test-utils.tsx";
import { CustomersPrograms, Programs } from "./Programs.tsx";

const areas = [
  {
    id: "dns",
    name: "DNS",
    about: "Records",
    most: Level.ALL,
    mostInProject: Level.ALL,
    all: "remove a domain's DNS",
  },
  {
    id: "backups",
    name: "Backups",
    about: "When",
    most: Level.CHANGE,
    mostInProject: Level.CHANGE,
  },
  { id: "bills", name: "Bills", about: "Payments", most: Level.SEE },
];
const ago = (days: number) => timestampFromDate(new Date(Date.now() - days * 24 * 3600 * 1000));

function show(over: {
  customerId?: string;
  resellerId?: string;
  programs?: object[];
  customersCan?: boolean;
  calls?: unknown[];
  fails?: string;
}) {
  const {
    customerId = "",
    resellerId = "",
    programs = [],
    customersCan = true,
    calls = [],
    fails,
  } = over;
  const does = (what: string) => (req: object) => {
    const plain = (k: string, v: unknown) => (k === "$typeName" ? undefined : v);
    calls.push({ [what]: JSON.parse(JSON.stringify(req, plain)) });
    if (fails) throw new ConnectError(fails, Code.AlreadyExists);
    return {};
  };
  const gives = (what: string) => (req: object) => ({
    ...does(what)(req),
    program: { id: "p9", name: "Books" },
    key: "ikp_secret",
  });
  renderWithApi(
    <StepUpProvider>
      <Programs
        customerId={customerId}
        resellerId={resellerId}
        title="Your programs"
        intro="They work with it."
      />
      {customerId === "" && resellerId === "" && <CustomersPrograms />}
    </StepUpProvider>,
    createRouterTransport(({ service }) => {
      service(ProgramService, {
        listPrograms: () =>
          create(ListProgramsResponseSchema, {
            areas,
            customersCan,
            most: 2,
            projects: [{ id: "a1", name: "shop" }],
            programs: programs.map((p) => create(ProgramOfOthersSchema, p)),
          }),
        createProgram: gives("create"),
        changeProgram: does("change"),
        addKey: gives("key"),
        endKey: does("end"),
        stopProgram: does("stop"),
        letProgramGoOn: does("goOn"),
        removeProgram: does("remove"),
        setCustomersPrograms: does("customers"),
      });
    }),
  );
}

const deploy = {
  id: "p1",
  name: "Deploy",
  may: [{ area: "dns", level: Level.CHANGE }],
  onlyFrom: ["192.0.2.0/24"],
  madeBy: "Anna",
  madeAt: ago(10),
  projectId: "a1",
  projectName: "shop",
  keys: [
    {
      id: "k1",
      ending: "b9p3",
      madeAt: ago(10),
      usedAt: ago(1),
      usedFrom: "192.0.2.7",
      endsAt: ago(-355),
    },
  ],
};

describe("the programs", () => {
  it("makes one of a reseller's, for what they look after", async () => {
    const calls: unknown[] = [];
    show({
      calls,
      resellerId: "agency",
      programs: [{ ...deploy, stoppedAt: ago(1), stoppedByHost: true }],
    });
    expect(await screen.findByText("Stopped by the host")).toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: "Make a program…" }));
    const form = screen.getByRole("form", { name: "Make a program" });
    fireEvent.change(within(form).getByLabelText("Name"), { target: { value: "Shop" } });
    fireEvent.click(within(form).getByRole("button", { name: "Make it, with a key" }));
    expect(await screen.findByLabelText("Key")).toHaveValue("ikp_secret");
    expect(calls).toMatchObject([
      { create: { customerId: "", resellerId: "agency", name: "Shop" } },
    ]);
  });

  it("makes one with only what is ticked, and shows its key once", async () => {
    const calls: unknown[] = [];
    show({ calls });
    fireEvent.click(await screen.findByRole("button", { name: "Make a program…" }));
    const form = screen.getByRole("form", { name: "Make a program" });
    fireEvent.change(within(form).getByLabelText("Name"), { target: { value: "Books" } });
    const bills = within(form).getByRole("group", { name: "Bills" });
    expect(
      within(bills)
        .getAllByRole("radio")
        .map((r) => r.parentElement?.textContent),
    ).toEqual(["Nothing", "See"]);
    expect(within(bills).getByLabelText("Nothing")).toBeChecked();
    fireEvent.click(within(bills).getByLabelText("See"));
    const dns = within(form).getByRole("group", { name: "DNS" });
    fireEvent.click(within(dns).getByLabelText("All"));
    expect(within(form).getByText(/it can remove a domain's DNS, without a passkey/)).toBeVisible();
    fireEvent.change(within(form).getByLabelText("Only from these addresses"), {
      target: { value: "192.0.2.1\n 2001:db8::/48, " },
    });
    fireEvent.click(within(form).getByRole("button", { name: "Make it, with a key" }));
    expect(await screen.findByLabelText("Key")).toHaveValue("ikp_secret");
    expect(calls).toEqual([
      {
        create: {
          customerId: "",
          resellerId: "",
          name: "Books",
          projectId: "",
          may: [
            { area: "dns", level: Level.ALL },
            { area: "bills", level: Level.SEE },
          ],
          onlyFrom: ["192.0.2.1", "2001:db8::/48"],
          keyLife: { days: 365, noEnd: false },
        },
      },
    ]);
    expect(screen.queryByRole("form")).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "I have it" }));
    expect(screen.queryByLabelText("Key")).toBeNull();
  });

  it("has less for a single project", async () => {
    const calls: { create: { may: unknown; projectId: string; keyLife: unknown } }[] = [];
    show({ calls, customerId: "c1" });
    fireEvent.click(await screen.findByRole("button", { name: "Make a program…" }));
    fireEvent.change(screen.getByLabelText("Name"), { target: { value: "Deploy" } });
    fireEvent.click(within(screen.getByRole("group", { name: "Bills" })).getByLabelText("See"));
    fireEvent.click(
      within(screen.getByRole("group", { name: "Backups" })).getByLabelText("See and change"),
    );
    fireEvent.change(screen.getByLabelText("For"), { target: { value: "a1" } });
    expect(screen.queryByRole("group", { name: "Bills" })).toBeNull();
    fireEvent.change(screen.getByLabelText("Its key is good for"), { target: { value: "0" } });
    fireEvent.click(screen.getByRole("button", { name: "Make it, with a key" }));
    await waitFor(() => expect(calls).toHaveLength(1));
    expect(calls[0]?.create).toMatchObject({
      customerId: "c1",
      projectId: "a1",
      may: [{ area: "backups", level: Level.CHANGE }],
      keyLife: { days: 0, noEnd: true },
    });
  });

  it("keeps what was written if it fails", async () => {
    show({ fails: "another program has this name" });
    fireEvent.click(await screen.findByRole("button", { name: "Make a program…" }));
    fireEvent.change(screen.getByLabelText("Name"), { target: { value: "Books" } });
    fireEvent.click(screen.getByRole("button", { name: "Make it, with a key" }));
    expect(await screen.findByText(/^Another program has this name/)).toBeVisible();
    expect(screen.getByLabelText("Name")).toHaveValue("Books");
    expect(screen.queryByLabelText("Key")).toBeNull();
  });

  it("shows what one may do, changes, stops and removes it, and gives it another key", async () => {
    const calls: unknown[] = [];
    show({ calls, programs: [deploy] });
    const item = (await screen.findByText("DNS: see and change")).closest("li") as HTMLElement;
    expect(
      within(item).getByText(/Only the project shop · Only from 192\.0\.2\.0\/24 · Made by Anna/),
    ).toBeVisible();
    expect(within(item).getByText(/from 192\.0\.2\.7 · Good until/)).toBeVisible();
    fireEvent.click(within(item).getByRole("button", { name: "Stop it: Deploy" }));
    await waitFor(() => expect(calls).toEqual([{ stop: { id: "p1" } }]));
    await waitFor(() =>
      expect(
        within(item).getByRole("button", { name: "Make a second key…: Deploy" }),
      ).toBeEnabled(),
    );
    fireEvent.click(within(item).getByRole("button", { name: "Make a second key…: Deploy" }));
    fireEvent.change(within(item).getByLabelText("The new key is good for"), {
      target: { value: "90" },
    });
    fireEvent.click(within(item).getByRole("button", { name: "Make the key" }));
    expect(await screen.findByLabelText("Key")).toHaveValue("ikp_secret");
    expect(calls[1]).toEqual({ key: { id: "p1", keyLife: { days: 90, noEnd: false } } });
    fireEvent.click(
      within(item).getByRole("button", { name: "End it: the key that ends in b9p3" }),
    );
    await waitFor(() => expect(calls[2]).toEqual({ end: { id: "p1", keyId: "k1" } }));
    await waitFor(() =>
      expect(within(item).getByRole("button", { name: "Change…: Deploy" })).toBeEnabled(),
    );
    fireEvent.click(within(item).getByRole("button", { name: "Change…: Deploy" }));
    const form = screen.getByRole("form", { name: "Change Deploy" });
    expect(within(form).queryByLabelText("For")).toBeNull();
    expect(
      within(within(form).getByRole("group", { name: "DNS" })).getByLabelText("See and change"),
    ).toBeChecked();
    fireEvent.click(within(within(form).getByRole("group", { name: "DNS" })).getByLabelText("See"));
    fireEvent.click(within(form).getByRole("button", { name: "Save" }));
    await waitFor(() =>
      expect(calls[3]).toEqual({
        change: {
          id: "p1",
          name: "Deploy",
          may: [{ area: "dns", level: Level.SEE }],
          onlyFrom: ["192.0.2.0/24"],
        },
      }),
    );
    fireEvent.click(await screen.findByRole("button", { name: "Remove…: Deploy" }));
    fireEvent.click(screen.getByRole("button", { name: "Remove Deploy" }));
    await waitFor(() => expect(calls[4]).toEqual({ remove: { id: "p1" } }));
  });

  it("lets a stopped one go on, and says who stopped it", async () => {
    const calls: unknown[] = [];
    show({
      calls,
      customerId: "c1",
      programs: [{ ...deploy, stoppedAt: ago(1), stoppedByHost: true }],
    });
    expect(await screen.findByText("Stopped by the host")).toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: "Let it go on: Deploy" }));
    await waitFor(() => expect(calls).toEqual([{ goOn: { id: "p1" } }]));
  });

  it("has no more than there can be, and none if the host turned them off", async () => {
    show({
      customerId: "c1",
      programs: [deploy, { ...deploy, id: "p2", name: "Other" }],
      customersCan: false,
    });
    expect(await screen.findByText(/Those that are here do nothing/)).toBeVisible();
    expect(screen.queryByRole("button", { name: "Make a program…" })).toBeNull();
  });

  it("lets the host turn them off for customers", async () => {
    const calls: unknown[] = [];
    show({ calls, programs: [deploy, { ...deploy, id: "p2", name: "Other" }] });
    expect(await screen.findByRole("button", { name: "Make a program…" })).toBeDisabled();
    fireEvent.click(screen.getByRole("switch", { name: "Your customers can make programs, too" }));
    await waitFor(() => expect(calls).toEqual([{ customers: { can: false } }]));
  });
});

describe("what is said of a program", () => {
  const p = (over: object) => create(ProgramOfOthersSchema, { ...deploy, ...over });
  const now = new Date();
  const list = create(ListProgramsResponseSchema, { areas }).areas;

  it("says what it may do, in the order of the areas", () => {
    expect(
      whatItMay(
        p({
          may: [
            { area: "bills", level: 1 },
            { area: "dns", level: 3 },
          ],
        }).may,
        list,
      ),
    ).toBe("DNS: all · Bills: see");
    expect(whatItMay([], list)).toBe("Nothing yet");
  });
  it("reads addresses however they are written", () => {
    expect(readNetworks(" 192.0.2.1,2001:db8::/48;\n10.0.0.0/8 ")).toEqual([
      "192.0.2.1",
      "2001:db8::/48",
      "10.0.0.0/8",
    ]);
    expect(readNetworks(" ")).toEqual([]);
  });
  it("tells of what is not in order", () => {
    expect(troubles(p({}), now)).toEqual([]);
    expect(troubles(p({ projectGone: true, makerLeft: true, keys: [] }), now)).toHaveLength(3);
    const idle = { ...deploy.keys[0], usedAt: ago(100) };
    expect(troubles(p({ keys: [idle] }), now)[0]).toMatch(/three months/);
    const [never, fresh] = p({ keys: [{ madeAt: ago(100) }, { madeAt: ago(5) }] }).keys;
    if (!never || !fresh) throw new Error("no keys");
    expect([isIdle(never, now), isIdle(fresh, now)]).toEqual([true, false]);
  });
});
