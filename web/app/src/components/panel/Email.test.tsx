// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  AddMailDomainResponseSchema,
  AddMailPasswordResponseSchema,
  ChangeMailRecordsResponseSchema,
  CreateMailboxesResponseSchema,
  CreateMailboxResponseSchema,
  DomainBesideOthersSchema,
  FakesAdvice,
  FetchMailAgainResponseSchema,
  FetchMailResponseSchema,
  GetMailReportsResponseSchema,
  LetSendAgainResponseSchema,
  ListMailRecordsResponseSchema,
  ListMailResponseSchema,
  ListMessagesResponseSchema,
  ListZonesResponseSchema,
  LookAtMailDomainResponseSchema,
  type MailAddress,
  MailAddressSchema,
  type Mailbox,
  MailboxSchema,
  type MailDomain,
  MailDomainSchema,
  type MailFetch,
  MailFetchSchema,
  MailFetchState,
  MailRecordPurpose,
  MailRecordSchema,
  MailRecordState,
  MailService,
  MailState,
  MailUse,
  MessageState,
  RemoveMailAddressResponseSchema,
  RemoveMailboxResponseSchema,
  RemoveMailDomainResponseSchema,
  RemoveMailPasswordResponseSchema,
  SaveMailAddressResponseSchema,
  SetMailboxFilterResponseSchema,
  SetMailFakesResponseSchema,
  SetRestResponseSchema,
  SpamLevel,
  StopFetchingMailResponseSchema,
  type StoppedSenderSchema,
  StopReason,
  UpdateMailboxResponseSchema,
  ZoneService,
} from "@innkeeper/api";
import { useLocation } from "@tanstack/react-router";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { beforeAll, describe, expect, it, vi } from "vitest";
import * as saving from "../../lib/saveFile.ts";
import { StepUpProvider } from "../StepUp.tsx";
import { expectAccessible, loadWindows, renderWithApi, signedIn } from "../test-utils.tsx";
import { Email } from "./Email.tsx";

const at = timestampFromDate(new Date("2026-12-26T10:00:00Z"));

const bakery: MessageInitShape<typeof MailDomainSchema> = {
  id: "d1",
  projectId: "p1",
  name: "example.com",
  state: MailState.READY,
  use: MailUse.NOT_YET,
  foundServers: ["mx.old.example"],
  lookedAt: at,
};

const anna: MessageInitShape<typeof MailboxSchema> = {
  id: "b1",
  domainId: "d1",
  address: "anna@example.com",
  sizeBytes: 1n << 30n,
  usedBytes: 1n << 29n,
  messages: 1200,
  countedAt: at,
  passwords: [{ id: "w1", name: "First password", createdAt: at }],
};

const info: MessageInitShape<typeof MailAddressSchema> = {
  id: "a1",
  domainId: "d1",
  address: "info@example.com",
  to: ["anna@example.com", "x@far.example"],
};

/** The page as the router has it: what is open stands in the address. */
function Page({ canManage }: { canManage: boolean }) {
  const item = useLocation({ select: (l) => l.pathname.split("/")[5] });
  return (
    <Email
      projectId="p1"
      canManage={canManage}
      item={item ? decodeURIComponent(item) : undefined}
    />
  );
}

interface World {
  domains?: MessageInitShape<typeof MailDomainSchema>[];
  mailboxes?: MessageInitShape<typeof MailboxSchema>[];
  answer?: MessageInitShape<typeof ListMailResponseSchema>;
  /** Where the DNS is, and what stands in the way there. */
  zone?: string;
  inTheWay?: { mx?: string[]; spf?: string[] };
  states?: Partial<Record<MailRecordPurpose, MailRecordState>>;
  refuse?: Record<string, (req: never) => ConnectError | undefined>;
  stopped?: MessageInitShape<typeof StoppedSenderSchema>[];
  reports?: MessageInitShape<typeof GetMailReportsResponseSchema>;
}

function show(
  world: World = {},
  {
    canManage = true,
    me,
    item = "",
  }: {
    canManage?: boolean;
    me?: Parameters<typeof signedIn>[1];
    /** What is open as the page comes: an address, or a domain. */
    item?: string;
  } = {},
) {
  const did = vi.fn();
  let domains: MailDomain[] = (world.domains ?? [bakery]).map((d) => create(MailDomainSchema, d));
  let boxes: Mailbox[] = (world.mailboxes ?? [anna]).map((b) => create(MailboxSchema, b));
  let addresses: MailAddress[] = [create(MailAddressSchema, info)];
  let changed = false;
  let stopped = world.stopped ?? [];
  let refuseFakes = world.reports?.refuseFakes ?? false;
  const take = (name: string, req: unknown) => {
    const { $typeName: _, ...rest } = req as Record<string, unknown>;
    did(name, rest);
    const e = world.refuse?.[name]?.(req as never);
    if (e) throw e;
  };
  const fetched = (change: Partial<MailFetch>) => {
    const fetch = Object.assign(create(MailFetchSchema, boxes[0]?.fetch), change);
    boxes = boxes.map((b, i) => (i === 0 ? Object.assign({}, b, { fetch }) : b));
    return fetch;
  };
  const transport = createRouterTransport(({ service }) => {
    signedIn(service, me);
    service(ZoneService, {
      listZones: () =>
        create(ListZonesResponseSchema, {
          zones: [{ name: "example.com" }, { name: "example.org" }],
        }),
    });
    service(MailService, {
      listMail: () =>
        create(ListMailResponseSchema, {
          domains,
          mailboxes: boxes,
          addresses,
          server: "host1.example.net",
          usualSizeBytes: 1n << 30n,
          serverState: MailState.READY,
          looksForSpam: true,
          stopped,
          ...world.answer,
        }),
      addMailDomain: (req) => {
        take("add", req);
        const domain = create(MailDomainSchema, { ...bakery, id: "d2", name: req.name });
        domains = [...domains, domain];
        return create(AddMailDomainResponseSchema, { domain });
      },
      lookAtMailDomain: (req) => {
        take("look", req);
        domains = domains.map((d) => create(MailDomainSchema, { ...d, use: MailUse.USED }));
        return create(LookAtMailDomainResponseSchema, { domain: domains[0] });
      },
      listMailRecords: () => {
        const record = (
          purpose: MailRecordPurpose,
          name: string,
          type: string,
          data: string,
          own: string[] = [],
        ) =>
          create(MailRecordSchema, {
            purpose,
            name,
            type,
            data,
            state: world.states?.[purpose] ?? MailRecordState.MISSING,
            found: purpose === MailRecordPurpose.MX ? ["mx.old.example"] : [],
            byItself: !!world.zone && (own.length === 0 || changed),
            inTheWay: changed ? [] : own,
          });
        const host = "host1.example.net.";
        return create(ListMailRecordsResponseSchema, {
          zone: world.zone ?? "",
          records: [
            record(
              MailRecordPurpose.MX,
              "example.com",
              "MX",
              `10 ${host}`,
              world.inTheWay?.mx ?? [],
            ),
            record(
              MailRecordPurpose.SPF,
              "example.com",
              "TXT",
              "v=spf1 a:host1.example.net ~all",
              world.inTheWay?.spf ?? [],
            ),
            record(MailRecordPurpose.DKIM, "ik1._domainkey.example.com", "TXT", "v=DKIM1; p=AAAA"),
            record(MailRecordPurpose.DMARC, "_dmarc.example.com", "TXT", "v=DMARC1; p=none"),
            record(MailRecordPurpose.IMAP, "_imaps._tcp.example.com", "SRV", `0 1 993 ${host}`),
          ],
        });
      },
      changeMailRecords: (req) => {
        take("records", req);
        changed = true;
        return create(ChangeMailRecordsResponseSchema, {});
      },
      setRest: (req) => {
        take("rest", req);
        domains = domains.map((d) => create(MailDomainSchema, { ...d, rest: req.to }));
        return create(SetRestResponseSchema, {});
      },
      removeMailDomain: (req) => {
        take("removeDomain", req);
        domains = [];
        return create(RemoveMailDomainResponseSchema, {});
      },
      createMailbox: (req) => {
        take("create", req);
        const mailbox = create(MailboxSchema, {
          ...anna,
          id: "b2",
          address: `${req.name}@example.com`,
          sizeBytes: req.sizeBytes,
          usedBytes: 0n,
        });
        boxes = [...boxes, mailbox];
        return create(CreateMailboxResponseSchema, {
          mailbox,
          password: req.password ? "" : "made-for-you",
        });
      },
      createMailboxes: (req) => {
        take("list", req);
        const results = req.mailboxes.map((m) => ({
          address: m.address,
          problem: boxes.some((b) => b.address === m.address)
            ? "There is a mailbox of this name already."
            : "",
          mailboxId: req.check ? "" : `new-${m.address}`,
          password: req.check || m.password ? "" : `made-for-${m.address}`,
        }));
        if (!req.check && results.every((r) => !r.problem)) {
          boxes = [
            ...boxes,
            ...results.map((r) =>
              create(MailboxSchema, { ...anna, id: r.mailboxId, address: r.address }),
            ),
          ];
        }
        return create(CreateMailboxesResponseSchema, { results });
      },
      fetchMail: (req) => {
        take("fetch", req);
        return create(FetchMailResponseSchema, {
          fetch: fetched({
            state: MailFetchState.WAITING,
            host: req.host,
            username: req.username,
            hourly: req.hourly,
            forgetAt: at,
          }),
        });
      },
      fetchMailAgain: (req) => {
        take("again", req);
        return create(FetchMailAgainResponseSchema, {
          fetch: fetched({ state: MailFetchState.FETCHING, bytes: 5n << 20n }),
        });
      },
      stopFetchingMail: (req) => {
        take("stop", req);
        return create(StopFetchingMailResponseSchema, {
          fetch: fetched({
            state: MailFetchState.ENDED,
            forgetAt: undefined,
            nextAt: undefined,
          }),
        });
      },
      updateMailbox: (req) => {
        take("size", req);
        boxes = boxes.map((b) => create(MailboxSchema, { ...b, sizeBytes: req.sizeBytes }));
        return create(UpdateMailboxResponseSchema, {});
      },
      removeMailbox: (req) => {
        take("remove", req);
        boxes = boxes.filter((b) => b.id !== req.mailboxId);
        return create(RemoveMailboxResponseSchema, {});
      },
      addMailPassword: (req) => {
        take("password", req);
        return create(AddMailPasswordResponseSchema, { password: "another-one" });
      },
      removeMailPassword: (req) => {
        take("takeBack", req);
        boxes = boxes.map((b) => create(MailboxSchema, { ...b, passwords: [] }));
        return create(RemoveMailPasswordResponseSchema, {});
      },
      getMailReports: () =>
        create(GetMailReportsResponseSchema, {
          advice: FakesAdvice.NO_REPORTS,
          ...world.reports,
          ...(refuseFakes && { refuseFakes, advice: FakesAdvice.DONE }),
        }),
      setMailFakes: (req) => {
        take("fakes", req);
        refuseFakes = req.refuse;
        return create(SetMailFakesResponseSchema, {});
      },
      listMessages: (req) => {
        take("messages", req);
        return create(ListMessagesResponseSchema, {
          more: true,
          messages: [
            {
              id: "A1",
              at,
              from: "x@far.example",
              to: "anna@example.com",
              by: "info@example.com",
              state: MessageState.JUNK,
              score: 9,
              signs: "BAYES_SPAM",
            },
            {
              at,
              out: true,
              from: "anna@example.com",
              to: "y@far.example",
              state: MessageState.REFUSED,
              said: "550 No such user",
            },
            { id: "C3", at, out: true, to: "z@far.example", state: MessageState.WAITING },
          ],
        });
      },
      letSendAgain: (req) => {
        take("letGo", req);
        stopped = stopped.map((s) => ({ ...s, letGo: true }));
        return create(LetSendAgainResponseSchema, {});
      },
      setMailboxFilter: (req) => {
        take("filter", req);
        boxes = boxes.map((b) => create(MailboxSchema, { ...b, filter: req.filter }));
        return create(SetMailboxFilterResponseSchema, { mailbox: boxes[0] });
      },
      saveMailAddress: (req) => {
        take("address", req);
        addresses = [
          ...addresses.filter((a) => a.address !== `${req.name}@example.com`),
          create(MailAddressSchema, {
            ...info,
            id: "a2",
            address: `${req.name}@example.com`,
            to: req.to,
          }),
        ];
        return create(SaveMailAddressResponseSchema, {});
      },
      removeMailAddress: (req) => {
        take("removeAddress", req);
        addresses = [];
        return create(RemoveMailAddressResponseSchema, {});
      },
    });
  });
  const view = renderWithApi(
    <StepUpProvider>
      <Page canManage={canManage} />
    </StepUpProvider>,
    transport,
    `/panel/projects/p1/email/${item}`,
  );
  return { ...view, did };
}

const click = (name: string | RegExp) => fireEvent.click(screen.getByRole("button", { name }));
const type = (label: string | RegExp, value: string) =>
  fireEvent.change(screen.getByLabelText(label), { target: { value } });
const domain = { item: "example.com" };
const annas = { item: "anna@example.com" };
/** One of them, at the side of the list. */
const side = async (name = "anna@example.com") =>
  within(await screen.findByRole("dialog", { name }));

beforeAll(loadWindows);

describe("Email", () => {
  it("lists what is under a domain, and adds another one", async () => {
    const { did, container } = show();
    const list = await screen.findByRole("list", { name: "Email under example.com" });
    const [box, lead] = within(list).getAllByRole("listitem");
    expect(box).toHaveTextContent(
      /^anna@example.comOne phone or program reads it.Room in anna@example.com: 512 MiB of 1.0 GiB/,
    );
    expect(lead).toHaveTextContent("info@example.comLeads to anna and x@far.example");
    expect(screen.getByText("One mailbox, and one address that leads to others.")).toBeVisible();
    // What could be better about its mail, with the way to where it is mended.
    const checks = await screen.findByRole("list", { name: "How the mail of example.com is" });
    expect(checks).toHaveTextContent("Could be better: Its mail still arrives elsewhere");
    await waitFor(() =>
      expect(checks).toHaveTextContent("Not good: Others may take your mail for spam"),
    );
    await expectAccessible(container);
    click("Add a domain");
    click("Add the domain");
    expect(await screen.findByText("Enter a domain, such as example.com.")).toBeVisible();
    // The likely ones are those whose DNS is here, without those that have mail.
    await waitFor(() =>
      expect(
        [...document.querySelectorAll<HTMLOptionElement>("datalist option")].map((o) => o.value),
      ).toEqual(["example.org"]),
    );
    type("Domain", " example.org ");
    click("Add the domain");
    await screen.findByRole("heading", { name: "example.org", level: 1 });
    expect(did).toHaveBeenCalledWith("add", {
      projectId: "p1",
      name: "example.org",
      besideOthers: false,
    });
  });

  it("asks staff before it is beside somebody else's", async () => {
    const { did } = show({
      refuse: {
        add: ((req: { besideOthers: boolean }) =>
          req.besideOthers
            ? undefined
            : new ConnectError("somebody else has it", Code.FailedPrecondition, undefined, [
                {
                  desc: DomainBesideOthersSchema,
                  value: { domain: "example.org", other: "x.example.org", project: "bikes" },
                },
              ])) as (req: never) => ConnectError | undefined,
      },
    });
    await screen.findByRole("list", { name: "Email under example.com" });
    click("Add a domain");
    type("Domain", "example.org");
    click("Add the domain");
    fireEvent.click(await screen.findByRole("button", { name: "Add example.org all the same" }));
    await screen.findByRole("heading", { name: "example.org", level: 1 });
    expect(did).toHaveBeenLastCalledWith("add", expect.objectContaining({ besideOthers: true }));
  });

  it("asks whose a domain is whose mail came here before", async () => {
    const proof = {
      domain: "example.com",
      recordName: "_innkeeper.example.com",
      recordValue: "aword",
    };
    const { container } = show({ domains: [{ ...bakery, state: MailState.APPLYING, proof }] });
    expect(await screen.findByText("It has no mail here yet")).toBeVisible();
    fireEvent.click(screen.getByRole("link", { name: "How that goes" }));
    expect(await screen.findByText("Show that example.com is yours")).toBeVisible();
    expect(screen.getByText(/It has no mail here until you show that it is yours/)).toBeVisible();
    expect(screen.getByLabelText("Value of the TXT record")).toHaveValue("aword");
    await expectAccessible(container);
  });

  it("says why there can be no mail", async () => {
    show(
      { domains: [], answer: { server: "", why: "the server has no host name of its own" } },
      { me: {} },
    );
    expect(await screen.findByText("the server has no host name of its own")).toBeVisible();
    expect(screen.queryByRole("button", { name: "Add a domain" })).toBeNull();
    expect(screen.queryByRole("link", { name: "To the settings" })).toBeNull();
  });

  it("leads staff to the settings", async () => {
    show({ domains: [], answer: { server: "", why: "the server has no host name of its own" } });
    expect(await screen.findByRole("link", { name: "To the settings" })).toBeVisible();
  });

  it("tells staff of a server without a certificate", async () => {
    show({ answer: { serverMessage: "there is no certificate yet" } });
    expect(await screen.findByText("there is no certificate yet")).toBeVisible();
  });

  it("adds a mailbox in a small window", async () => {
    const { did } = show();
    await screen.findByRole("list", { name: "Email under example.com" });
    click("Add a mailbox");
    const window = within(await screen.findByRole("dialog", { name: "Add a mailbox" }));
    expect(await window.findByLabelText("Domain")).toHaveValue("example.com");
    fireEvent.change(window.getByLabelText("Its address"), { target: { value: "Bert" } });
    fireEvent.click(window.getByRole("button", { name: "Add it" }));
    expect(await window.findByText("made-for-you")).toBeVisible();
    expect(did).toHaveBeenCalledWith("create", expect.objectContaining({ name: "bert" }));
    fireEvent.click(window.getByRole("button", { name: "Done" }));
    expect(screen.queryByText("made-for-you")).toBeNull();
    expect(await screen.findByRole("link", { name: "bert@example.com" })).toBeVisible();
  });

  it("opens one at the side, and goes back to the list", async () => {
    show();
    const link = await screen.findByRole("link", { name: "anna@example.com" });
    link.focus();
    fireEvent.click(link);
    const one = await side();
    expect(one.getByText("1,200 messages")).toBeVisible();
    expect(one.getByRole("meter")).toHaveAttribute("aria-valuetext", "512 MiB of 1.0 GiB");
    await expectAccessible();
    fireEvent.click(one.getByRole("button", { name: "Close" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    await waitFor(() => expect(link).toHaveFocus());
  });

  it("says that one is gone", async () => {
    show({}, { item: "old@example.com" });
    expect(
      await screen.findByText("There is no old@example.com here, or it was removed."),
    ).toBeVisible();
  });

  it("fetches mail from another server", async () => {
    const { did } = show({}, annas);
    const one = await side();
    click(/^Bring its mail from another provider/);
    const form = await screen.findByRole("form", { name: "Fetch mail into anna@example.com" });
    click("Fetch the mail");
    expect(await screen.findByText("Enter the password that the mailbox has there.")).toBeVisible();
    expect(did).not.toHaveBeenCalledWith("fetch", expect.anything());
    expect(within(form).getByLabelText("User name there")).toHaveValue("anna@example.com");
    type("The old server", "imap.gmail.com");
    expect(screen.getByRole("link", { name: "How to make one" })).toBeVisible();
    type("The old server", "outlook.office365.com");
    expect(screen.getByText(/Microsoft takes no passwords over IMAP/)).toBeVisible();
    type("The old server", "mail.old.example");
    expect(screen.queryByText(/Microsoft takes/)).toBeNull();
    type("Password there", "old secret");
    await expectAccessible();
    click("Fetch the mail");
    expect(
      await one.findByText("Mail from mail.old.example is fetched as soon as it is its turn."),
    ).toBeVisible();
    expect(did).toHaveBeenCalledWith("fetch", {
      mailboxId: "b1",
      host: "mail.old.example",
      port: 993,
      username: "anna@example.com",
      password: "old secret",
      hourly: true,
    });
    // While it waits, it can only be stopped, or entered anew.
    expect(screen.queryByRole("button", { name: "Fetch what is new now" })).toBeNull();
    click("Stop it, and forget the password");
    expect(await screen.findByText(/Nothing is fetched any more/)).toBeVisible();
    // The password is gone: it is asked for again.
    expect(await screen.findByLabelText("Password there")).toHaveValue("");
    expect(screen.getByLabelText("The old server")).toHaveValue("mail.old.example");
  });

  it("says what came from another server, and what did not", async () => {
    const fetch = {
      state: MailFetchState.DONE,
      host: "mail.old.example",
      port: 993,
      username: "anna",
      hourly: true,
      forgetAt: at,
      fetchedAt: at,
      nextAt: at,
      messages: 2n,
      brought: 1203n,
    };
    show({ mailboxes: [{ ...anna, fetch }] }, annas);
    const one = await side();
    expect(one.getByText(/^1,203 messages came from mail.old.example, the last/)).toBeVisible();
    click(/^Bring its mail from another provider/);
    click("Fetch what is new now");
    expect(
      await one.findByText("Fetching mail from mail.old.example: 5.0 MiB so far."),
    ).toBeVisible();
  });

  it("says why no mail could be fetched", async () => {
    const problem = "mail.old.example does not take the user name or the password.";
    show(
      {
        mailboxes: [
          {
            ...anna,
            fetch: { state: MailFetchState.FAILED, host: "mail.old.example", problem, nextAt: at },
          },
        ],
      },
      annas,
    );
    await side();
    expect(
      screen.getByText("No mail could be fetched from mail.old.example").parentElement,
    ).toHaveTextContent(/does not take the user name or the password. It is tried again at/);
    await expectAccessible();
  });

  it("makes mailboxes from a list, after a look at it", async () => {
    const save = vi.spyOn(saving, "saveFile").mockImplementation(() => undefined);
    const { did, container } = show();
    fireEvent.click(await screen.findByRole("button", { name: "Several from a list" }));
    await screen.findByRole("heading", { name: "Mailboxes from a list" });
    click("Look at the list");
    expect(await screen.findByText(/There is no mailbox in it/)).toBeVisible();
    type("One mailbox on each line", "Email;Quota;Password\nbert;500;\nanna;250;her own password");
    click("Look at the list");
    const table = await screen.findByRole("table", { name: "Mailboxes of the list" });
    expect(table).toHaveTextContent("bert@example.com500 MiBa new one");
    expect(table).toHaveTextContent("anna@example.com250 MiBfrom the list");
    expect(container).not.toHaveTextContent("her own password");
    await expectAccessible(container);
    // One is there already, which only the control plane knows.
    click("Make the 2 mailboxes");
    expect(await screen.findByText("There is a mailbox of this name already.")).toBeVisible();
    expect(screen.getByText(/^A line has something wrong/)).toBeVisible();
    expect(within(table).getAllByRole("row")[1]).toHaveTextContent(/^3anna/);
    expect(did.mock.calls.filter(([what, r]) => what === "list" && !r.check)).toEqual([]);

    click("Change the list");
    type("One mailbox on each line", "Email;Quota;Password\nbert;500;\ncarl;250;his own password");
    click("Look at the list");
    fireEvent.change(await screen.findByLabelText("Fetch the mail of all from this server"), {
      target: { value: "mail.old.example" },
    });
    // Bert has no password there.
    expect(screen.getByText("It has no password for mail.old.example.")).toBeVisible();
    expect(screen.getByRole("button", { name: "Make the 2 mailboxes" })).toBeDisabled();
    fireEvent.change(screen.getByLabelText("Fetch the mail of all from this server"), {
      target: { value: "" },
    });
    click("Make the 2 mailboxes");
    expect(await screen.findByText("2 mailboxes are made")).toBeVisible();
    expect(did).toHaveBeenLastCalledWith("list", {
      projectId: "p1",
      check: false,
      mailboxes: [
        expect.objectContaining({ address: "bert@example.com", sizeBytes: 500n << 20n }),
        expect.objectContaining({ address: "carl@example.com", password: "his own password" }),
      ],
    });
    click("Save the passwords");
    const [name, , content] = save.mock.calls[0] ?? [];
    expect(name).toBe("passwords-example.com.csv");
    const text = new TextDecoder().decode((content as Uint8Array[])[0]);
    expect(text).toContain("bert@example.com,made-for-bert@example.com");
    expect(text).not.toContain("carl");
    click("Done");
    expect(await screen.findByRole("list", { name: "Email under example.com" })).toHaveTextContent(
      "carl@example.com",
    );
    save.mockRestore();
  });

  it("goes on where it broke off", async () => {
    const many = Array.from({ length: 30 }, (_, i) => `box${i}`).join("\n");
    let calls = 0;
    const { did } = show({
      refuse: {
        list: ((r: { check: boolean }) =>
          !r.check && ++calls === 2
            ? new ConnectError("the server is away", Code.Unavailable)
            : undefined) as (req: never) => ConnectError | undefined,
      },
    });
    fireEvent.click(await screen.findByRole("button", { name: "Several from a list" }));
    await screen.findByRole("heading", { name: "Mailboxes from a list" });
    type("One mailbox on each line", many);
    click("Look at the list");
    click("Make the 30 mailboxes");
    expect(await screen.findByText("25 mailboxes are made")).toBeVisible();
    click("Make the 5 mailboxes");
    expect(await screen.findByText("30 mailboxes are made")).toBeVisible();
    expect(did.mock.lastCall?.[1].mailboxes.map((m: { address: string }) => m.address)).toEqual(
      [25, 26, 27, 28, 29].map((n) => `box${n}@example.com`),
    );
  });

  it("says when each password was last used", async () => {
    show(
      {
        mailboxes: [
          {
            ...anna,
            passwords: [
              { id: "w1", name: "Phone", createdAt: at, lastUsedOn: "2026-12-28" },
              { id: "w2", name: "From the old server", createdAt: at, unusedSince: "2126-12-01" },
              {
                id: "w3",
                name: "New",
                createdAt: at,
                unusedSince: "2026-12-26",
              },
              { id: "w4", name: "Unknown", createdAt: at },
            ],
          },
        ],
      },
      annas,
    );
    await side();
    const list = within(screen.getByRole("list", { name: "Passwords of anna@example.com" }));
    const items = list.getAllByRole("listitem").map((i) => i.textContent);
    expect(items[0]).toMatch(/^Phone Last used on .*2026/);
    expect(items[1]).toMatch(/Not used since .*2126/);
    expect(items[2]).toMatch(/^New Not used yet/);
    expect(items[3]).toMatch(/^Unknown Since .*2026/);
  });

  it("adds passwords and takes them back", async () => {
    const { did } = show({}, annas);
    const one = await side();
    click("Let another phone or program in");
    click("Make the password");
    expect(await screen.findByText(/^Say what the password is for/)).toBeVisible();
    type("Which one?", "Anna's phone");
    click("Make the password");
    expect(await screen.findByLabelText("Password")).toHaveValue("another-one");
    expect(did).toHaveBeenCalledWith("password", {
      mailboxId: "b1",
      name: "Anna's phone",
      password: "",
    });
    click("Take back First password");
    expect(await one.findByText(/^Nobody can sign in to it/)).toBeVisible();
    expect(did).toHaveBeenCalledWith("takeBack", { mailboxId: "b1", passwordId: "w1" });
  });

  it("changes a size, and warns of one that is too small", async () => {
    const { did } = show({}, annas);
    await side();
    click("Change its size");
    const form = within(screen.getByRole("form", { name: "Size of anna@example.com" }));
    fireEvent.change(form.getByLabelText("Size (GiB)"), { target: { value: "0.1" } });
    expect(form.getByText(/^It has more than that already/)).toBeVisible();
    fireEvent.change(form.getByLabelText("Size (GiB)"), { target: { value: "4" } });
    fireEvent.click(form.getByRole("button", { name: "Save the size" }));
    await waitFor(() =>
      expect(did).toHaveBeenCalledWith("size", { mailboxId: "b1", sizeBytes: 4n << 30n }),
    );
  });

  it("says how strict a mailbox is with spam", async () => {
    const { did } = show({}, annas);
    await side();
    expect(screen.getByRole("radio", { name: "Normal" })).toBeChecked();
    fireEvent.click(screen.getByRole("radio", { name: "Strict" }));
    expect(screen.getByText(/The least doubt is enough for Junk/)).toBeVisible();
    const saved = (filter: object) =>
      waitFor(() =>
        expect(did).toHaveBeenLastCalledWith(
          "filter",
          expect.objectContaining({ mailboxId: "b1", filter: expect.objectContaining(filter) }),
        ),
      );
    await saved({ level: SpamLevel.STRICT, allow: [], block: [] });
    await waitFor(() => expect(screen.getByRole("radio", { name: "Strict" })).toBeChecked());
    click("Always let in, and never");
    await expectAccessible();
    type("Always comes in", "friend.example\nx@far.example");
    type("Never comes in", "pest.example");
    click("Save");
    await saved({
      level: SpamLevel.STRICT,
      allow: ["friend.example", "x@far.example"],
      block: ["pest.example"],
    });
    await waitFor(() => expect(screen.queryByRole("button", { name: "Save" })).toBeNull());
    click("Always let in, and never");
    expect(screen.getByLabelText("Never comes in")).toHaveValue("pest.example");
  });

  it("says that nobody looks for spam", async () => {
    show({ answer: { looksForSpam: false } }, annas);
    await side();
    expect(screen.getByText(/This server does not look for spam/)).toBeVisible();
  });

  it("says who is stopped and why, and lets it go", async () => {
    const { did, container } = show({
      stopped: [
        {
          id: "s1",
          sender: "shop",
          at,
          reason: StopReason.NOBODY_THERE,
          refused: 40,
          recipients: 1060,
          examples: ["x@far.example: 550 No such user"],
          held: 12,
        },
      ],
    });
    const says = "The project’s sites and apps cannot send mail for now";
    expect(await screen.findByText(says)).toBeVisible();
    expect(screen.getByText(/40 of the 1,060 addresses that it wrote to did not/)).toBeVisible();
    expect(screen.getByText("x@far.example: 550 No such user")).toBeVisible();
    await expectAccessible(container);
    fireEvent.click(screen.getByLabelText("Send the 12 messages that were held back, too"));
    click("Let the project send again");
    expect(await screen.findByText(/can send again in a moment/)).toBeVisible();
    expect(did).toHaveBeenCalledWith("letGo", { projectId: "p1", stopId: "s1", sendHeld: true });
    // It is there on a domain's own page, too.
    fireEvent.click(await screen.findByRole("link", { name: "All about it" }));
    await screen.findByRole("heading", { name: "example.com", level: 1 });
    expect(screen.getByText(/can send again in a moment/)).toBeVisible();
  });

  it("asks for new passwords before a stolen mailbox can send again", async () => {
    show({
      stopped: [
        {
          id: "s1",
          mailboxId: "b1",
          sender: "anna@example.com",
          at,
          reason: StopReason.NETWORKS,
          networks: 23,
          needsPasswords: true,
        },
      ],
    });
    expect(await screen.findByText("anna@example.com cannot send mail for now")).toBeVisible();
    expect(screen.getByText(/it was used from 23 networks/)).toBeVisible();
    expect(screen.getByText(/First take back all passwords/)).toBeVisible();
    expect(screen.getByRole("button", { name: "Let anna@example.com send again" })).toBeDisabled();
  });

  it("says what became of a message", async () => {
    const { did, container } = show();
    fireEvent.change(await screen.findByLabelText("Address"), {
      target: { value: " far.example " },
    });
    fireEvent.change(screen.getByLabelText("How far back"), { target: { value: "7" } });
    click("Look");
    const list = await screen.findByRole("list", { name: "Messages" });
    expect(did).toHaveBeenCalledWith("messages", {
      projectId: "p1",
      search: "far.example",
      days: 7,
    });
    expect(within(list).getByText("In Junk")).toBeVisible();
    expect(within(list).getByText("It looked like spam (9: BAYES_SPAM).")).toBeVisible();
    expect(within(list).getByText("Came back")).toBeVisible();
    expect(within(list).getByText("550 No such user")).toBeVisible();
    expect(within(list).getByText("It is on its way.")).toBeVisible();
    expect(screen.getByText(/There are more, which are older/)).toBeVisible();
    await expectAccessible(container);
  });

  it("says who sends in a domain's name, and has others refuse fakes", async () => {
    const { did, container } = show({
      reports: {
        advice: FakesAdvice.READY,
        since: at,
        until: at,
        reporters: ["google.com", "yahoo.com"],
        sources: [
          { address: "198.51.100.9", name: "mail.far.example", messages: 1200n, refused: 7n },
          { address: "203.0.113.5", own: true, messages: 30n, passed: 30n },
          { address: "198.51.100.10", messages: 1n, passed: 1n },
          { address: "198.51.100.11", name: "news.example", messages: 10n, passed: 4n },
        ],
        connections: 42n,
        connectionsFailed: 2n,
        failures: ["certificate-expired"],
        record: "v=DMARC1; p=none; rua=mailto:mail-reports@example.com",
        reportsHere: true,
      },
    });
    fireEvent.click(await screen.findByRole("link", { name: "Have them refuse fakes" }));
    const list = within(await screen.findByRole("list", { name: "Servers that sent" }));
    const lines = list.getAllByRole("listitem").map((l) => l.textContent);
    expect(lines).toEqual([
      "mail.far.example None proved198.51.100.9, 7 refused or put into Junk1,200 messages",
      "Your server All proved203.0.113.530 messages",
      "198.51.100.10 All provedIt has no name in the DNS1 message",
      "news.example 4 of 10 proved198.51.100.1110 messages",
    ]);
    expect(screen.getByText(/Of 42 connections that brought mail here, 2 could/)).toBeVisible();
    expect(screen.getByText(/as reported by google.com, yahoo.com/)).toBeVisible();
    expect(screen.queryByText(/is another one, and has no reports sent/)).toBeNull();
    await expectAccessible(container);
    click("Have others refuse fakes");
    expect(await screen.findByText(/Others are asked to refuse messages/)).toBeVisible();
    expect(did).toHaveBeenCalledWith("fakes", { domainId: "d1", refuse: true });
    click("Do not ask them any more");
    expect(await screen.findByText("You can have others refuse fakes now")).toBeVisible();
    expect(did).toHaveBeenLastCalledWith("fakes", { domainId: "d1", refuse: false });
  });

  it("says why there are no reports", async () => {
    show({ reports: { record: "v=DMARC1; p=none" } }, domain);
    expect(await screen.findByText(/There are no reports yet/)).toBeVisible();
    expect(screen.getByText(/is another one, and has no reports sent/)).toBeVisible();
    expect(screen.getByText("rua=mailto:mail-reports@example.com")).toBeVisible();
  });

  it("removes a mailbox after a question", async () => {
    const { did } = show({}, annas);
    await side();
    click("Remove this mailbox…");
    expect(screen.getByText("All mail in anna@example.com goes with it.")).toBeVisible();
    expect(did).not.toHaveBeenCalled();
    click("Remove anna@example.com");
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(did).toHaveBeenCalledWith("remove", { mailboxId: "b1" });
    await waitFor(() =>
      expect(screen.getByRole("list", { name: "Email under example.com" })).not.toHaveTextContent(
        "anna@example.com",
      ),
    );
  });

  it("adds, changes and removes addresses that lead to others", async () => {
    const { did } = show();
    fireEvent.click(
      await screen.findByRole("button", { name: "Add an address that leads to others" }),
    );
    await side("An address that leads to others");
    click("Add the address");
    expect(await screen.findByText("Enter at least one address.")).toBeVisible();
    // One with the name of a mailbox is that mailbox.
    type("Name", "anna");
    type("Leads to", "x@far.example");
    click("Add the address");
    expect(await screen.findByText(/^That is a mailbox/)).toBeVisible();
    type("Name", "sales");
    type("Leads to", "anna@example.com\nbert@far.example");
    await expectAccessible();
    click("Add the address");
    await screen.findByRole("link", { name: "sales@example.com" });
    expect(did).toHaveBeenCalledWith("address", {
      domainId: "d1",
      name: "sales",
      to: ["anna@example.com", "bert@far.example"],
    });
    fireEvent.click(screen.getByRole("link", { name: "info@example.com" }));
    await side("info@example.com");
    expect(screen.getByLabelText("Leads to")).toHaveValue("anna@example.com\nx@far.example");
    click("Remove info@example.com");
    await waitFor(() =>
      expect(screen.queryByRole("link", { name: "info@example.com" })).toBeNull(),
    );
    expect(did).toHaveBeenLastCalledWith("removeAddress", { domainId: "d1", addressId: "a1" });
  });

  it("sends copies of a mailbox's mail on", async () => {
    const { did } = show({}, annas);
    await side();
    click(/^Send copies to somebody/);
    type("Copies go to", "x@far.example");
    click("Save");
    await waitFor(() =>
      expect(did).toHaveBeenCalledWith("address", {
        domainId: "d1",
        name: "anna",
        to: ["x@far.example"],
      }),
    );
    expect(await screen.findByText("They go to x@far.example")).toBeVisible();
    click("Close");
    expect(await screen.findByText(/Copies go to x@far.example\./)).toBeVisible();
  });

  it("says who gets the rest", async () => {
    const { did } = show({}, domain);
    fireEvent.change(await screen.findByLabelText("All other addresses"), {
      target: { value: "anna@example.com" },
    });
    await waitFor(() =>
      expect(did).toHaveBeenCalledWith("rest", { domainId: "d1", to: "anna@example.com" }),
    );
  });

  it("looks for one among many, under each of the domains", async () => {
    const mailboxes = Array.from({ length: 14 }, (_, i) => ({
      ...anna,
      id: `m${i}`,
      domainId: i < 10 ? "d1" : "d2",
      address: i < 10 ? `box${i}@example.com` : `box${i}@example.org`,
    }));
    show({ domains: [bakery, { ...bakery, id: "d2", name: "example.org" }], mailboxes });
    expect(await screen.findByRole("list", { name: "Email under example.org" })).toBeVisible();
    // Each says how its own mail is, so there is no card about the only one.
    expect(screen.queryByRole("list", { name: /^How the mail of/ })).toBeNull();
    type("Find one", "box12");
    expect(screen.queryByRole("list", { name: "Email under example.com" })).toBeNull();
    expect(screen.getAllByRole("link", { name: /^box/ })).toHaveLength(1);
    type("Find one", "nobody");
    expect(screen.getByText("No address has that.")).toBeVisible();
  });

  it("says how to set up a phone or a computer", async () => {
    show({ answer: { webmail: true } });
    expect(await screen.findByRole("link", { name: "webmail.example.com" })).toHaveAttribute(
      "href",
      "https://webmail.example.com/",
    );
    click("Set up a phone or a computer");
    const window = await screen.findByRole("dialog", { name: "Set up a phone or a computer" });
    expect(window).toHaveTextContent("host1.example.net, port 993, SSL/TLS");
    await expectAccessible();
  });

  it("shows which records to enter at another provider", async () => {
    const { did, container } = show({}, domain);
    expect(await screen.findByText(/^The DNS of example.com is at another provider/)).toBeVisible();
    const list = within(screen.getByRole("list", { name: "Records for mail" }));
    expect(list.getAllByRole("listitem")).toHaveLength(4);
    expect(list.getByLabelText("Value of the MX record")).toHaveValue("10 host1.example.net.");
    expect(list.getByText("Where mail goes (MX)").parentElement).toHaveTextContent("Missing");
    expect(screen.queryByRole("button", { name: "Let the mail come here…" })).toBeNull();
    await expectAccessible(container);
    click("Look again");
    await screen.findByRole("heading", { name: "Its mail comes here" });
    expect(did).toHaveBeenCalledWith("look", { domainId: "d1" });
  });

  it("lets the mail come here where the DNS is here", async () => {
    const { did } = show(
      {
        zone: "example.com",
        inTheWay: { mx: ["MX 10 mx.old.example."], spf: ["TXT v=spf1 mx -all"] },
      },
      domain,
    );
    const list = await screen.findByRole("list", { name: "Records for mail" });
    expect(list).toHaveTextContent("A record of your own is in its place: TXT v=spf1 mx -all.");
    expect(list).toHaveTextContent("Others see it once example.com leads here.");
    fireEvent.click(screen.getByRole("button", { name: "Add what is missing" }));
    await waitFor(() =>
      expect(did).toHaveBeenCalledWith("records", { domainId: "d1", mx: false, spf: true }),
    );
  });

  it("asks before the mail comes here", async () => {
    const { did } = show(
      { zone: "example.com", inTheWay: { mx: ["MX 10 mx.old.example."] } },
      domain,
    );
    fireEvent.click(await screen.findByRole("button", { name: "Let the mail come here…" }));
    expect(screen.getByText("MX 10 mx.old.example.")).toBeVisible();
    expect(did).not.toHaveBeenCalled();
    click("Let it come here");
    await waitFor(() =>
      expect(did).toHaveBeenCalledWith("records", { domainId: "d1", mx: true, spf: false }),
    );
    await waitFor(() =>
      expect(screen.queryByRole("button", { name: "Let the mail come here…" })).toBeNull(),
    );
  });

  it("says that mail goes elsewhere again", async () => {
    show({ domains: [{ ...bakery, use: MailUse.NO_LONGER }] }, domain);
    expect(await screen.findByText(/came here, and goes to mx.old.example now/)).toBeVisible();
  });

  it("removes a domain with its name typed", async () => {
    const { did } = show({}, domain);
    fireEvent.click(await screen.findByRole("button", { name: "Remove…" }));
    const remove = screen.getByRole("button", { name: "Remove the mail of example.com" });
    expect(remove).toBeDisabled();
    type("Type example.com to confirm", "example.com");
    fireEvent.click(remove);
    expect(await screen.findByText("No mail yet")).toBeVisible();
    expect(did).toHaveBeenCalledWith("removeDomain", { domainId: "d1" });
  });

  it("changes nothing for those who may only look", async () => {
    show({}, { canManage: false, ...domain });
    await screen.findByRole("list", { name: "Records for mail" });
    expect(screen.getByText(/^Mail to all other addresses/)).toHaveTextContent("is refused.");
    const names = () => screen.getAllByRole("button").map((b) => b.textContent);
    expect([...new Set(names())]).toEqual(["Copy"]);
    fireEvent.click(screen.getByRole("link", { name: "Email" }));
    fireEvent.click(await screen.findByRole("link", { name: "anna@example.com" }));
    await side();
    expect(names()).toEqual([""]); // the one that closes it
  });
});
