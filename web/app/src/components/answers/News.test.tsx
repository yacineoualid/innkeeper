// SPDX-License-Identifier: AGPL-3.0-only

import type { MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromMs } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  NewsEditorService,
  type NewsInListSchema,
  NewsReaders,
  NewsService,
  NewsState,
  type SaveNewsRequest,
  type WrittenNewsSchema,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { fromField, toField } from "../../lib/localTime.ts";
import { StepUpProvider } from "../StepUp.tsx";
import { expectAccessible, renderWithApi, signedIn } from "../test-utils.tsx";
import { AllNews, UnreadNews } from "./News.tsx";
import { NewsEditor } from "./NewsEditor.tsx";

const day = (n: number) => timestampFromMs(Date.UTC(2027, 0, n, 12));

function readers(titles: Record<string, boolean>) {
  const news: MessageInitShape<typeof NewsInListSchema>[] = Object.entries(titles).map(
    ([title, unread], i) => ({
      id: title,
      title,
      text: `**Text** of ${title}, [more](/store/help/x)`,
      language: "de",
      unread,
      shownFrom: day(5 - i),
    }),
  );
  const marked: string[] = [];
  const transport = createRouterTransport(({ service }) => {
    signedIn(service, {});
    service(NewsService, {
      listNews: () => ({ news }),
      markNewsRead: (r) => {
        marked.push(r.id);
        for (const n of news) if (n.id === r.id) n.unread = false;
        return {};
      },
    });
  });
  return { transport, marked };
}

describe("news in the panel", () => {
  it("stands on the first page until somebody has read it", async () => {
    const s = readers({ PHP: true, Holiday: true, Third: true, Old: false });
    const { container } = renderWithApi(
      <StepUpProvider>
        <UnreadNews />
      </StepUpProvider>,
      s.transport,
    );
    const list = () => screen.getByRole("list", { name: "What is new" });
    expect(await screen.findByRole("heading", { level: 3, name: "PHP" })).toBeVisible();
    expect(within(list()).getAllByRole("article")).toHaveLength(2);
    expect(screen.getByText("And 1 more.")).toBeVisible();
    expect(within(list()).getAllByRole("link", { name: "more" })[0]).toHaveAttribute(
      "href",
      "/store/help/x?language=de",
    );
    expect(screen.getByRole("link", { name: "All news" })).toHaveAttribute("href", "/panel/news");
    await expectAccessible(container);
    for (const title of ["PHP", "Holiday", "Third"]) {
      fireEvent.click(await screen.findByRole("button", { name: `I have read it: ${title}` }));
      await waitFor(() => expect(screen.queryByText(new RegExp(`of ${title}`))).toBeNull());
    }
    expect(s.marked).toEqual(["PHP", "Holiday", "Third"]);
    expect(screen.queryByText("News")).toBeNull();
  });

  it("is all in a list", async () => {
    const { container } = renderWithApi(<AllNews />, readers({ PHP: true, Old: false }).transport);
    const items = within(await screen.findByRole("list", { name: "News" })).getAllByRole("article");
    expect(items[0]).toHaveTextContent(/^PHPNewJanuary 5, 2027Text of PHP, more$/);
    expect(items[0]).toHaveAttribute("lang", "de");
    expect(items[1]).toHaveTextContent(/^OldJanuary 4/);
    await expectAccessible(container);
  });

  it("says that there is none", async () => {
    renderWithApi(<AllNews />, readers({}).transport);
    expect(await screen.findByText("There is no news")).toBeVisible();
  });
});

type Written = MessageInitShape<typeof WrittenNewsSchema>;

const php: Written = {
  id: "php",
  readers: NewsReaders.EVERYBODY,
  texts: [
    { language: "en", title: "PHP 8.5", text: "It is here." },
    { language: "de", title: "PHP 8.5 ist da", text: "Es ist da." },
  ],
  shownFrom: timestampFromMs(Date.UTC(2027, 0, 5, 12, 0, 30)),
  state: NewsState.SHOWN,
};
const moves: Written = {
  id: "moves",
  readers: NewsReaders.SERVER,
  serverId: "s1",
  texts: [{ language: "en", title: "The server moves", text: "On Monday." }],
  shownFrom: day(3),
  shownUntil: day(4),
  email: true,
  emailedAt: day(3),
  emailedCustomers: 1,
  state: NewsState.OVER,
};
const idea: Written = {
  id: "idea",
  readers: NewsReaders.CUSTOMERS,
  texts: [{ language: "de", title: "Eine Idee", text: "Nur so." }],
  state: NewsState.DRAFT,
};

function editors({ emails = true, news = [idea, php, moves] } = {}) {
  const calls = { saved: [] as SaveNewsRequest[], deleted: [] as string[] };
  const now = { refuse: undefined as ConnectError | undefined };
  let all = news;
  const transport = createRouterTransport(({ service }) => {
    signedIn(service);
    service(NewsEditorService, {
      listWrittenNews: () => ({
        news: all,
        servers: [
          { id: "s1", name: "alpha", customers: 12 },
          { id: "s2", name: "beta", customers: 1 },
        ],
        emails,
      }),
      saveNews: (r) => {
        calls.saved.push(r);
        if (now.refuse) throw now.refuse;
        return { id: "new" };
      },
      deleteNews: (r) => {
        calls.deleted.push(r.id);
        all = all.filter((n) => n.id !== r.id);
        return {};
      },
    });
  });
  const { container } = renderWithApi(
    <StepUpProvider>
      <NewsEditor />
    </StepUpProvider>,
    transport,
  );
  return { calls, now, container };
}

describe("the staff's news", () => {
  it("says for whom each is, and whether it is shown", async () => {
    const { calls, container } = editors();
    const items = within(await screen.findByRole("list", { name: "News" })).getAllByRole(
      "listitem",
    );
    expect(items[0]).toHaveTextContent(/^Eine IdeeDraftFor customers, GermanChange…/);
    expect(items[1]).toHaveTextContent(
      /^PHP 8.5Shown nowFor everybody, English and German, from Jan 5, 2027/,
    );
    expect(items[2]).toHaveTextContent(
      /^The server movesOverFor those on alpha, English, from Jan 3, .*, until Jan 4, .*, sent to one customer on Jan 3, 2027/,
    );
    await expectAccessible(container);
    fireEvent.click(screen.getByRole("button", { name: "Delete Eine Idee…" }));
    fireEvent.click(screen.getByRole("button", { name: "Delete it: Eine Idee" }));
    await waitFor(() => expect(screen.queryByText("Eine Idee")).toBeNull());
    expect(calls.deleted).toEqual(["idea"]);
  });

  it("is written in one language or two, and shown from now on", async () => {
    const { calls, now, container } = editors({ news: [] });
    expect(await screen.findByText("No news yet")).toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: "Write news…" }));
    fireEvent.change(screen.getByLabelText("Title in English"), { target: { value: "Closed" } });
    fireEvent.change(screen.getByLabelText("Text in English"), { target: { value: "**Monday**" } });
    fireEvent.click(screen.getByRole("button", { name: "Write it in German, too" }));
    fireEvent.change(screen.getByLabelText("Title in German"), { target: { value: "Zu" } });
    fireEvent.change(screen.getByLabelText("Text in German"), { target: { value: "Montag" } });
    expect(screen.getByRole("heading", { name: "Closed" })).toBeVisible();
    expect(screen.getByRole("heading", { name: "Zu" })).toBeVisible();
    // For everybody there is no email.
    expect(screen.queryByLabelText("Send it by email, too")).toBeNull();
    await expectAccessible(container);
    now.refuse = new ConnectError("write a text", Code.InvalidArgument);
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText("Write a text.")).toBeVisible();
    now.refuse = undefined;
    fireEvent.click(screen.getByRole("button", { name: "Leave English out" }));
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText("No news yet")).toBeVisible();
    expect(calls.saved[0]?.news?.texts).toHaveLength(2);
    expect(calls.saved[1]).toMatchObject({
      now: true,
      withoutAdvertising: false,
      news: {
        id: "",
        readers: NewsReaders.EVERYBODY,
        texts: [{ language: "de", title: "Zu", text: "Montag" }],
        email: false,
      },
    });
    expect(calls.saved[1]?.news?.shownFrom).toBeUndefined();
  });

  it("goes by email to those on a server, without advertising", async () => {
    const { calls } = editors({ news: [idea] });
    fireEvent.click(await screen.findByRole("button", { name: "Change Eine Idee…" }));
    fireEvent.change(screen.getByLabelText("For whom"), { target: { value: "s1" } });
    fireEvent.click(screen.getByLabelText("Send it by email, too"));
    expect(screen.getByText(/^To the owners of 12 customers, whichever/)).toBeVisible();
    const clean = screen.getByLabelText("There is no advertising in it");
    expect(clean).toBeRequired();
    fireEvent.click(clean);
    fireEvent.click(screen.getByLabelText("From a time"));
    fireEvent.change(screen.getByLabelText("From"), { target: { value: "2027-02-01T08:30" } });
    fireEvent.change(screen.getByLabelText("Until"), { target: { value: "2027-02-02T08:30" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(calls.saved).toHaveLength(1));
    expect(calls.saved[0]).toMatchObject({
      now: false,
      withoutAdvertising: true,
      news: { id: "idea", readers: NewsReaders.SERVER, serverId: "s1", email: true },
    });
    expect(toField(calls.saved[0]?.news?.shownFrom)).toBe("2027-02-01T08:30");
    expect(toField(calls.saved[0]?.news?.shownUntil)).toBe("2027-02-02T08:30");

    // For whoever has other readers in mind after all, there is no email.
    fireEvent.click(await screen.findByRole("button", { name: "Change Eine Idee…" }));
    fireEvent.change(screen.getByLabelText("For whom"), { target: { value: "s2" } });
    fireEvent.click(screen.getByLabelText("Send it by email, too"));
    fireEvent.change(screen.getByLabelText("For whom"), { target: { value: "2" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(calls.saved).toHaveLength(2));
    expect(calls.saved[1]?.news).toMatchObject({ readers: NewsReaders.CUSTOMERS, email: false });
  });

  it("keeps the second at which it began, and can become a draft", async () => {
    const { calls } = editors();
    fireEvent.click(await screen.findByRole("button", { name: "Change PHP 8.5…" }));
    expect(screen.queryByLabelText("From now on")).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(calls.saved).toHaveLength(1));
    expect(calls.saved[0]?.news?.shownFrom?.seconds).toBe(
      BigInt(Date.UTC(2027, 0, 5, 12, 0, 30) / 1000),
    );
    fireEvent.click(await screen.findByRole("button", { name: "Change PHP 8.5…" }));
    fireEvent.change(screen.getByLabelText("Until"), { target: { value: "2027-02-02T08:30" } });
    fireEvent.click(screen.getByLabelText("Not yet: a draft"));
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(calls.saved).toHaveLength(2));
    expect(calls.saved[1]).toMatchObject({ now: false });
    expect(calls.saved[1]?.news?.shownFrom).toBeUndefined();
    expect(calls.saved[1]?.news?.shownUntil).toBeUndefined();
  });

  it("stays for whom it was once it has gone out", async () => {
    editors();
    fireEvent.click(await screen.findByRole("button", { name: "Change The server moves…" }));
    expect(screen.getByLabelText("For whom")).toBeDisabled();
    expect(screen.queryByLabelText("Send it by email, too")).toBeNull();
    expect(screen.queryByLabelText("Not yet: a draft")).toBeNull();
    expect(screen.getByText(/^It has gone out by email/)).toBeVisible();
  });

  it("does without emails where there is no relay", async () => {
    editors({ emails: false, news: [] });
    fireEvent.click(await screen.findByRole("button", { name: "Write news…" }));
    fireEvent.change(screen.getByLabelText("For whom"), { target: { value: "s2" } });
    expect(screen.getByLabelText("Send it by email, too")).toBeDisabled();
    expect(screen.getByText(/^There is no relay for emails/)).toBeVisible();
  });
});

describe("a time in a field", () => {
  it("is there and back again", () => {
    expect(toField(undefined)).toBe("");
    expect(fromField("")).toBeUndefined();
    expect(fromField("nonsense")).toBeUndefined();
    expect(toField(fromField("2027-03-04T05:06"))).toBe("2027-03-04T05:06");
  });
});
