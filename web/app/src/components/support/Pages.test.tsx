// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  BesideService,
  DeskService,
  HelpPageService,
  HelpService,
  ReadTicketResponseSchema,
  StatusService,
  TeamService,
  TicketMessageKind,
  TicketState,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { useState } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { StepUpProvider } from "../StepUp.tsx";
import { deskWorker, expectAccessible, renderWithApi, signedIn } from "../test-utils.tsx";
import { DeskTicket } from "./DeskTicket.tsx";
import { Help } from "./own/Help.tsx";
import { PutPage } from "./Pages.tsx";

const page = (slug: string, title: string, language = "en", customersOnly = false) => ({
  slug,
  title,
  language,
  begins: `How to: ${title}`,
  customersOnly,
});

const phone = page("phone", "Mail on a phone");
const phoneDe = page("phone", "E-Mail auf dem Handy", "de");
const bills = page("bills", "Your bills", "en", true);

function server({
  pages = true,
  address = "https://panel.example.com",
  permissions = deskWorker,
} = {}) {
  const calls = { sought: [] as string[] };
  const now = { refuse: false };
  const transport = createRouterTransport(({ service }) => {
    signedIn(service, { role: "owner", permissions });
    service(TeamService, { listMembers: () => ({}) });
    service(StatusService, {
      readStatus: () =>
        pages ? { shown: true, url: "https://status.example.com/index.html" } : {},
    });
    service(BesideService, {
      readBeside: () => ({}),
      readBesideJobs: () => ({}),
      listSavedAnswers: () => ({}),
    });
    service(HelpService, {
      readHelp: () => ({
        offered: true,
        host: "Ada Hosting",
        places: [{ customerId: "c1", name: "Tulips" }],
      }),
      listMyTickets: () => ({}),
    });
    service(HelpPageService, {
      listHelpPages: (r) => {
        if (r.text) calls.sought.push(`${r.language}: ${r.text}`);
        if (now.refuse) throw new ConnectError("no", Code.Unavailable);
        if (!pages) return {};
        if (r.text === "zebra") return {};
        if (r.text) return { pages: [phone, bills, page("a", "A"), page("b", "B")] };
        // A page that is not there in a language comes in the other one.
        return { pages: r.language === "de" ? [phoneDe, bills] : [phone, bills], address };
      },
    });
    service(DeskService, {
      readTicket: () =>
        create(ReadTicketResponseSchema, {
          ticket: { id: "t1", number: "T-1", subject: "Mail", state: TicketState.OPEN },
          messages: [
            { id: "m1", kind: TicketMessageKind.CUSTOMER, name: "Anna", text: "Help" },
            { id: "m2", kind: TicketMessageKind.STAFF, name: "Ben", text: "Like this" },
            { id: "m3", kind: TicketMessageKind.NOTE, name: "Ben", text: "Odd" },
          ],
          people: [{ name: "Anna", email: "anna@example.org" }],
        }),
    });
  });
  return { transport, calls, now };
}

function Box() {
  const [text, setText] = useState("");
  return (
    <>
      <output>{text}</output>
      <PutPage text={text} onText={setText} />
    </>
  );
}

afterEach(() => vi.unstubAllGlobals());

describe("help pages while somebody writes", () => {
  it("stand under a few words, three at most, and open beside them", async () => {
    vi.spyOn(navigator, "languages", "get").mockReturnValue(["de-AT", "en"]);
    const s = server();
    const { container } = renderWithApi(<Help />, s.transport);
    expect(
      await screen.findByRole("link", { name: "Look through the help pages" }),
    ).toHaveAttribute("href", "/store/help?language=de");
    expect(await screen.findByRole("link", { name: "The status page" })).toHaveAttribute(
      "href",
      "https://status.example.com/index.html",
    );
    // Before anybody asks, and in the same field.
    const words = screen.getByLabelText("What is it about?");
    // Two letters fit nearly everything.
    fireEvent.change(words, { target: { value: "ma" } });
    await new Promise((r) => setTimeout(r, 500));
    for (const typed of ["mai", "mail", "mail on my phone "]) {
      fireEvent.change(words, { target: { value: typed } });
    }
    const found = within(await screen.findByRole("region", { name: "This may answer it" }));
    // It waits until somebody pauses.
    expect(s.calls.sought).toEqual(["de: mail on my phone"]);
    expect(found.getAllByRole("listitem")).toHaveLength(3);
    const link = found.getByRole("link", { name: /^Mail on a phone/ });
    expect(link).toHaveAttribute("href", "/store/help/phone?language=en");
    expect(link).toHaveAttribute("target", "_blank");
    await expectAccessible(container);

    fireEvent.change(words, { target: { value: "zebra" } });
    await waitFor(() => expect(screen.queryByText("This may answer it")).toBeNull());
    fireEvent.change(words, { target: { value: "mail" } });
    expect(await screen.findByText("This may answer it")).toBeVisible();
    fireEvent.change(words, { target: { value: "" } });
    expect(screen.queryByText("This may answer it")).toBeNull();
    vi.restoreAllMocks();
  });

  it("are not missed if there are none, or if they do not come", async () => {
    const s = server({ pages: false });
    renderWithApi(<Help />, s.transport);
    await screen.findByRole("button", { name: "Ask Ada Hosting" });
    s.now.refuse = true;
    fireEvent.change(screen.getByLabelText("What is it about?"), { target: { value: "mail" } });
    await waitFor(() => expect(s.calls.sought).toHaveLength(1));
    expect(screen.queryByText("Look through the help pages")).toBeNull();
    expect(screen.queryByText("Is it only me?")).toBeNull();
    expect(screen.queryByText("This may answer it")).toBeNull();
    expect(screen.queryByRole("alert")).toBeNull();
  });
});

describe("help pages at the desk", () => {
  it("are put into an answer as a link, in either language", async () => {
    const s = server();
    const { container } = renderWithApi(<Box />, s.transport);
    const window = async () => {
      fireEvent.click(await screen.findByRole("button", { name: "A help page" }));
      const list = await screen.findByRole("list", { name: "Put in a link to a help page" });
      await waitFor(() => expect(within(list).getAllByRole("button")).toHaveLength(3));
      return within(list).getAllByRole("button");
    };
    const pages = await window();
    expect(pages.map((p) => p.textContent)).toEqual([
      expect.stringMatching(/^Mail on a phone, English/),
      expect.stringMatching(/^Your bills, English, for customers/),
      expect.stringMatching(/^E-Mail auf dem Handy, German/),
    ]);
    fireEvent.click(pages[2] as HTMLElement);
    fireEvent.click((await window())[0] as HTMLElement);
    expect(container.querySelector("output")?.textContent).toBe(
      "E-Mail auf dem Handy: https://panel.example.com/store/help/phone?language=de\n\n" +
        "Mail on a phone: https://panel.example.com/store/help/phone?language=en",
    );
    await expectAccessible(container);
  });

  it("begin with an answer of the staff's, if one may write them", async () => {
    const ticket = (permissions: string[]) =>
      renderWithApi(
        <StepUpProvider>
          <DeskTicket id="t1" myId="u" onSent={async () => undefined} />
        </StepUpProvider>,
        server({ permissions }).transport,
      );
    const { unmount } = ticket(deskWorker);
    // Neither what the customer wrote nor a note becomes one.
    const links = await screen.findAllByRole("link", { name: "Make it a help page…" });
    expect(links.map((l) => l.getAttribute("href"))).toEqual([
      "/console/answers?ticket=t1&message=m2",
    ]);
    expect(await screen.findByRole("button", { name: "A help page" })).toBeVisible();
    unmount();
    ticket(["support.read", "support.answer"]);
    expect(await screen.findByText("Like this")).toBeVisible();
    expect(screen.queryByText("Make it a help page…")).toBeNull();
  });
});
