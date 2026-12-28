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
import { expectAccessible, renderWithApi, signedIn } from "../test-utils.tsx";
import { DeskTicket } from "./DeskTicket.tsx";
import { Help } from "./Help.tsx";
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

function server({ pages = true, address = "https://panel.example.com" } = {}) {
  const calls = { sought: [] as string[] };
  const now = { refuse: false };
  const transport = createRouterTransport(({ service }) => {
    signedIn(service);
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
    expect(await screen.findByRole("link", { name: "Look at the help pages" })).toHaveAttribute(
      "href",
      "/store/help?language=de",
    );
    expect(await screen.findByRole("link", { name: "How the servers are" })).toHaveAttribute(
      "href",
      "https://status.example.com/index.html",
    );
    fireEvent.click(screen.getByRole("button", { name: "Ask for help" }));
    const words = screen.getByLabelText("In a few words");
    // Two letters fit nearly everything.
    fireEvent.change(words, { target: { value: "ma" } });
    await new Promise((r) => setTimeout(r, 500));
    for (const typed of ["mai", "mail", "mail on my phone "]) {
      fireEvent.change(words, { target: { value: typed } });
    }
    const found = within(await screen.findByRole("region", { name: "Perhaps this helps" }));
    // It waits until somebody pauses.
    expect(s.calls.sought).toEqual(["de: mail on my phone"]);
    expect(found.getAllByRole("listitem")).toHaveLength(3);
    const link = found.getByRole("link", { name: "Mail on a phone" });
    expect(link).toHaveAttribute("href", "/store/help/phone?language=en");
    expect(link).toHaveAttribute("target", "_blank");
    await expectAccessible(container);

    fireEvent.change(words, { target: { value: "zebra" } });
    await waitFor(() => expect(screen.queryByText("Perhaps this helps")).toBeNull());
    fireEvent.change(words, { target: { value: "mail" } });
    expect(await screen.findByText("Perhaps this helps")).toBeVisible();
    fireEvent.change(words, { target: { value: "" } });
    expect(screen.queryByText("Perhaps this helps")).toBeNull();
    vi.restoreAllMocks();
  });

  it("are not missed if there are none, or if they do not come", async () => {
    const s = server({ pages: false });
    renderWithApi(<Help />, s.transport);
    fireEvent.click(await screen.findByRole("button", { name: "Ask for help" }));
    s.now.refuse = true;
    fireEvent.change(screen.getByLabelText("In a few words"), { target: { value: "mail" } });
    await waitFor(() => expect(s.calls.sought).toHaveLength(1));
    expect(screen.queryByText("Look at the help pages")).toBeNull();
    expect(screen.queryByText("How the servers are")).toBeNull();
    expect(screen.queryByText("Perhaps this helps")).toBeNull();
    expect(screen.queryByRole("alert")).toBeNull();
  });
});

describe("help pages at the desk", () => {
  it("are put into an answer as a link, in either language", async () => {
    const s = server();
    const { container } = renderWithApi(<Box />, s.transport);
    const select = await screen.findByLabelText("Put in a link to a help page");
    await waitFor(() => expect(within(select).getAllByRole("option")).toHaveLength(4));
    expect(within(select).getAllByRole("option")).toEqual([
      expect.objectContaining({ textContent: "Choose…" }),
      expect.objectContaining({ textContent: "Mail on a phone (English)" }),
      expect.objectContaining({ textContent: "Your bills (English, for customers)" }),
      expect.objectContaining({ textContent: "E-Mail auf dem Handy (German)" }),
    ]);
    fireEvent.change(select, { target: { value: "2" } });
    fireEvent.change(select, { target: { value: "0" } });
    expect(container.querySelector("output")?.textContent).toBe(
      "E-Mail auf dem Handy: https://panel.example.com/store/help/phone?language=de\n\n" +
        "Mail on a phone: https://panel.example.com/store/help/phone?language=en",
    );
    await expectAccessible(container);
  });

  it("begin with an answer of the staff's, if one may write them", async () => {
    const s = server();
    const ticket = (canWrite: boolean) =>
      renderWithApi(
        <StepUpProvider>
          <DeskTicket
            id="t1"
            canAnswer
            canLook={false}
            canBill={false}
            canWrite={canWrite}
            myId="u"
          />
        </StepUpProvider>,
        s.transport,
      );
    const { unmount } = ticket(true);
    // Neither what the customer wrote nor a note becomes one.
    const links = await screen.findAllByRole("link", { name: "Make it a help page…" });
    expect(links.map((l) => l.getAttribute("href"))).toEqual([
      "/console/answers?ticket=t1&message=m2",
    ]);
    expect(await screen.findByLabelText("Put in a link to a help page")).toBeVisible();
    unmount();
    ticket(false);
    expect(await screen.findByText("Like this")).toBeVisible();
    expect(screen.queryByText("Make it a help page…")).toBeNull();
  });
});
