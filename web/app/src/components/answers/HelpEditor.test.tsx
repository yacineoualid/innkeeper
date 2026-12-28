// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromMs } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  DeskAiService,
  DeskService,
  HelpEditorService,
  PageSubject,
  ReadTicketResponseSchema,
  type SavePageRequest,
  TicketMessageKind,
  type WrittenPageSchema,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { StepUpProvider } from "../StepUp.tsx";
import { expectAccessible, renderWithApi, signedIn } from "../test-utils.tsx";
import type { TicketAnswer } from "./FromTicket.tsx";
import { HelpEditor } from "./HelpEditor.tsx";

type Page = MessageInitShape<typeof WrittenPageSchema>;

const day = timestampFromMs(Date.UTC(2027, 0, 5, 12));

function server({
  empty = false,
  pageId,
  from,
  ai = false,
}: {
  empty?: boolean;
  pageId?: string;
  from?: TicketAnswer;
  ai?: boolean;
} = {}) {
  const inList = { slug: "slow", subject: PageSubject.SITES, begins: "" };
  let pages: Page[] = empty
    ? []
    : [
        {
          id: "a",
          page: { ...inList, language: "en", title: "A slow website" },
          publishedAt: day,
          read: 12n,
          helped: 3,
          notHelped: 1,
        },
        {
          id: "b",
          page: { ...inList, language: "de", title: "Langsam", customersOnly: true },
          asBrought: true,
        },
        {
          id: "c",
          page: {
            ...inList,
            slug: "mail",
            subject: PageSubject.EMAIL,
            language: "en",
            title: "Mail",
          },
        },
      ];
  const calls = {
    saved: [] as SavePageRequest[],
    published: [] as [string, boolean][],
    deleted: [] as string[],
    took: [] as string[][],
    pictures: [] as number[],
    asked: [] as string[],
    lists: 0,
  };
  const now = { refuse: undefined as ConnectError | undefined };
  const transport = createRouterTransport(({ service }) => {
    signedIn(service);
    service(DeskService, {
      readTicket: () =>
        create(ReadTicketResponseSchema, {
          ticket: { id: "7", number: "T-7", subject: "Annas secret trouble" },
          messages: [
            { id: "m1", kind: TicketMessageKind.CUSTOMER, text: "My words" },
            { id: "m2", kind: TicketMessageKind.STAFF, text: "Hello Anna, do this." },
          ],
        }),
    });
    service(DeskAiService, {
      readDeskAi: () => ({ on: ai }),
      draftHelpPage: (r) => {
        calls.asked.push(`${r.ticketId} ${r.messageId} ${r.language}`);
        if (calls.asked.length === 1) throw new ConnectError("no money", Code.ResourceExhausted);
        return { title: "Doing this", subject: PageSubject.EMAIL, text: "Ask [person-1]." };
      },
    });
    service(HelpEditorService, {
      listWrittenPages: () => ({ pages }),
      readWrittenPage: (r) => {
        const page = pages.find((p) => p.id === r.id);
        if (!page) throw new ConnectError("somebody has deleted this page", Code.NotFound);
        return { page, text: `The text of ${page.page?.title}` };
      },
      savePage: (r) => {
        if (now.refuse) throw now.refuse;
        calls.saved.push(r);
        if (r.id) return { id: r.id };
        pages = [
          ...pages,
          { id: "new", page: { ...inList, slug: "x", language: r.language, title: r.title } },
        ];
        return { id: "new" };
      },
      publishPage: (r) => {
        calls.published.push([r.id, r.published]);
        pages = pages.map((p) =>
          p.id === r.id ? { ...p, publishedAt: r.published ? day : undefined } : p,
        );
        return {};
      },
      deletePage: (r) => {
        calls.deleted.push(r.id);
        pages = pages.filter((p) => p.id !== r.id);
        return {};
      },
      addPagePicture: (r) => {
        calls.pictures.push(r.content.length);
        return { id: "0190a3f4-0000-7000-8000-000000000001" };
      },
      listUsualPages: () => ({
        pages: [
          { slug: "bills", titles: { en: "Your bills", de: "Ihre Rechnungen" }, taken: ["de"] },
          { slug: "phone", titles: { en: "Mail on a phone", de: "Handy" } },
          { slug: "slow", titles: { en: "Slow", de: "Langsam" }, taken: ["en", "de"] },
        ],
      }),
      takeUsualPages: (r) => {
        calls.took.push(r.slugs);
        return { made: 1 };
      },
    });
  });
  const { container } = renderWithApi(
    <StepUpProvider>
      <HelpEditor
        pageId={pageId}
        from={from}
        onList={async () => {
          calls.lists++;
        }}
      />
    </StepUpProvider>,
    transport,
  );
  return { calls, now, container };
}

describe("the staff's help pages", () => {
  it("are listed with what is there in each language", async () => {
    const { container } = server();
    const sites = await screen.findByRole("list", { name: "Websites" });
    const items = within(sites).getAllByRole("listitem");
    expect(items).toHaveLength(1);
    expect(items[0]).toHaveTextContent(
      "A slow websiteEnglishPublishedRead 12 times, it helped 3 of 4 who said so" +
        "LangsamGermanDraftFor customersAs Innkeeper brought it",
    );
    expect(
      within(screen.getByRole("list", { name: "Email" })).getByRole("button", {
        name: "Write it in German, too…: Mail",
      }),
    ).toBeVisible();
    expect(within(sites).getByRole("link", { name: "Langsam" })).toHaveAttribute(
      "href",
      "/console/answers/b",
    );
    await expectAccessible(container);
  });

  it("are changed with a look at how it will be, and nobody leaves by accident", async () => {
    const { calls, now, container } = server({ pageId: "a" });
    const form = within(await screen.findByRole("form", { name: "Change a page" }));
    expect(form.getByLabelText("Language")).toBeDisabled();
    expect(form.getByRole("link", { name: "Open it as others see it" })).toHaveAttribute(
      "href",
      "/store/help/slow?language=en",
    );
    const text = form.getByLabelText("Text");
    expect(text).toHaveValue("The text of A slow website");
    fireEvent.change(text, { target: { value: "## Look\n\n[Here](https://a.test)" } });
    expect(screen.getByRole("heading", { level: 2, name: "Look" })).toBeVisible();
    expect(screen.getByRole("link", { name: "Here" })).toHaveAttribute("href", "https://a.test");
    await expectAccessible(container);

    fireEvent.click(screen.getByRole("button", { name: "All help pages" }));
    fireEvent.click(screen.getByRole("button", { name: "Go on writing" }));
    now.refuse = new ConnectError("write a text", Code.InvalidArgument);
    fireEvent.click(form.getByRole("button", { name: "Save" }));
    expect(await screen.findByText("Write a text.")).toBeVisible();
    now.refuse = undefined;
    fireEvent.click(form.getByLabelText("For customers only"));
    fireEvent.click(form.getByRole("button", { name: "Save" }));
    expect(await screen.findByText("Saved.")).toBeVisible();
    expect(calls.saved[0]).toMatchObject({
      id: "a",
      slug: "",
      title: "A slow website",
      text: "## Look\n\n[Here](https://a.test)",
      subject: PageSubject.SITES,
      customersOnly: true,
    });
    fireEvent.click(form.getByRole("button", { name: "Make it a draft again" }));
    expect(await form.findByRole("button", { name: "Save and publish" })).toBeVisible();
    expect(calls.published).toEqual([["a", false]]);
    fireEvent.click(screen.getByRole("button", { name: "All help pages" }));
    await waitFor(() => expect(calls.lists).toBe(1));
  });

  it("are written anew, with a picture where one writes", async () => {
    const { calls } = server();
    fireEvent.click(await screen.findByRole("button", { name: "Write it in German, too…: Mail" }));
    const form = within(screen.getByRole("form", { name: "A new page" }));
    expect(form.getByLabelText("Language")).toHaveValue("de");
    expect(form.getByLabelText("About")).toHaveValue(String(PageSubject.EMAIL));
    expect(form.getByRole("button", { name: "Save and publish" })).toBeDisabled();
    fireEvent.change(form.getByLabelText("Title"), { target: { value: "Post" } });
    const text = form.getByLabelText<HTMLTextAreaElement>("Text");
    fireEvent.change(text, { target: { value: "Vorher. Nachher." } });
    text.setSelectionRange(8, 8);
    const pick = form.getByLabelText("Add a picture…");
    fireEvent.change(pick, { target: { files: [new File([new Uint8Array(3 << 20)], "a.png")] } });
    expect(await screen.findByText(/^A picture can have 2.5 MB at most/)).toBeVisible();
    fireEvent.change(pick, { target: { files: [new File(["abc"], "a.png")] } });
    await waitFor(() =>
      expect(text.value).toBe(
        "Vorher.\n\n![What one sees here](picture:0190a3f4-0000-7000-8000-000000000001)\n\nNachher.",
      ),
    );
    expect(calls.pictures).toEqual([3]);
    expect(screen.getByRole("img", { name: "What one sees here" })).toHaveAttribute(
      "src",
      "/store/help-pictures/0190a3f4-0000-7000-8000-000000000001",
    );
    fireEvent.click(form.getByRole("button", { name: "Save and publish" }));
    expect(await screen.findByRole("form", { name: "Change a page" })).toBeVisible();
    expect(calls.saved[0]).toMatchObject({ id: "", slug: "mail", language: "de", title: "Post" });
    expect(calls.published).toEqual([["new", true]]);
    // From now on it is this one, and not another new one.
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(calls.saved[1]?.id).toBe("new"));
  });

  it("are deleted after a question", async () => {
    const { calls } = server({ pageId: "c" });
    fireEvent.click(await screen.findByRole("button", { name: "Delete it…" }));
    fireEvent.click(screen.getByRole("button", { name: "Delete the page" }));
    await waitFor(() => expect(calls.lists).toBe(1));
    expect(calls.deleted).toEqual(["c"]);
  });

  it("begin with an answer in a ticket, without the customer's words", async () => {
    const { calls, container } = server({ from: { ticket: "7", message: "m2" } });
    const form = within(await screen.findByRole("form", { name: "A new page" }));
    expect(form.getByLabelText("Text")).toHaveValue("Hello Anna, do this.");
    expect(form.getByLabelText("Title")).toHaveValue("");
    expect(form.getByLabelText("Language")).toBeEnabled();
    expect(screen.getByText("Everybody will be able to read this")).toBeVisible();
    expect(document.body).not.toHaveTextContent(/Annas secret trouble|My words/);
    await expectAccessible(container);

    // Nobody loses what they have written with a click beside the page.
    fireEvent.change(form.getByLabelText("Text"), { target: { value: "Do this." } });
    fireEvent.click(screen.getByRole("link", { name: "T-7" }));
    fireEvent.click(await screen.findByRole("button", { name: "Go on writing" }));
    await waitFor(() => expect(screen.queryByText("Leave without saving?")).toBeNull());
    fireEvent.change(form.getByLabelText("Title"), { target: { value: "Doing this" } });
    fireEvent.click(form.getByRole("button", { name: "Save" }));
    expect(await screen.findByText("Saved.")).toBeVisible();
    expect(calls.saved[0]).toMatchObject({ slug: "", title: "Doing this", text: "Do this." });
    fireEvent.click(screen.getByRole("link", { name: "T-7" }));
    await waitFor(() => expect(screen.queryByText("Leave without saving?")).toBeNull());
  });

  it("begin with what a language model made of an answer", async () => {
    const { calls, container } = server({ from: { ticket: "7", message: "m2" }, ai: true });
    fireEvent.click(await screen.findByRole("button", { name: "In German" }));
    expect(await screen.findByText("No money.")).toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: "In German" }));
    await waitFor(() => expect(screen.getByLabelText("Title")).toHaveValue("Doing this"));
    expect(calls.asked).toEqual(["7 m2 de", "7 m2 de"]);
    expect(screen.getByLabelText("Text")).toHaveValue("Ask [person-1].");
    expect(screen.getByLabelText("Language")).toHaveValue("de");
    expect(screen.getByLabelText("About")).toHaveValue(String(PageSubject.EMAIL));
    expect(screen.getByText(/A language model wrote what is here now/)).toBeVisible();
    // It is a draft, and nothing was saved.
    expect(calls.saved).toEqual([]);
    await expectAccessible(container);
  });

  it.each(["m1", "none"])("do not begin with %s", async (message) => {
    server({ from: { ticket: "7", message } });
    expect(await screen.findByText("There is no such answer in this ticket.")).toBeVisible();
    expect(screen.queryByRole("form")).toBeNull();
  });

  it("begin with those that Innkeeper brings", async () => {
    const { calls, container } = server({ empty: true });
    expect(await screen.findByText("No help pages yet")).toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: "Pages that Innkeeper brings…" }));
    const form = within(await screen.findByRole("form", { name: "Pages that Innkeeper brings" }));
    // One that is there in both languages is not offered any more.
    expect(await form.findAllByRole("checkbox")).toHaveLength(2);
    await expectAccessible(container);
    fireEvent.click(form.getByLabelText("Your bills"));
    fireEvent.click(form.getByRole("button", { name: "Take over one page" }));
    await waitFor(() => expect(calls.took).toEqual([["phone"]]));
    await waitFor(() => expect(screen.queryByRole("form")).toBeNull());
  });
});
