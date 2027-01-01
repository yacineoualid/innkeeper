// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromMs } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  type AddTicketFileRequest,
  type AnswerMyTicketRequest,
  type AnswerTicketRequest,
  DeskService,
  HelpService,
  ReadMyTicketResponseSchema,
  ReadTicketResponseSchema,
  TeamService,
  TicketFileService,
  TicketFileState,
  TicketMessageKind,
  TicketState,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import * as files from "../../lib/saveFile.ts";
import { StepUpProvider } from "../StepUp.tsx";
import { deskWorker, expectAccessible, renderWithApi, signedIn } from "../test-utils.tsx";
import { DeskSettings } from "./DeskSettings.tsx";
import { DeskTicket } from "./DeskTicket.tsx";
import { Question } from "./own/Question.tsx";

const at = timestampFromMs(Date.UTC(2027, 0, 4, 12));

afterEach(() => {
  vi.restoreAllMocks();
});

type Mine = MessageInitShape<typeof ReadMyTicketResponseSchema>;
type Theirs = MessageInitShape<typeof ReadTicketResponseSchema>;

function server(
  messages: Mine["messages"] = [],
  desk: Theirs["messages"] = [],
  permissions = deskWorker,
) {
  const calls = {
    parts: [] as AddTicketFileRequest[],
    removed: [] as string[],
    answers: [] as AnswerMyTicketRequest[],
    desk: [] as AnswerTicketRequest[],
    secrets: 0,
  };
  const sizes = new Map<string, [string, number]>();
  const transport = createRouterTransport(({ service }) => {
    signedIn(service, { role: "owner", permissions });
    service(TeamService, { listMembers: () => ({}) });
    service(TicketFileService, {
      addTicketFile: (r) => {
        calls.parts.push(r);
        if (r.name.endsWith(".exe")) {
          throw new ConnectError(
            `${r.name} is not taken: it is a program or a script`,
            Code.InvalidArgument,
          );
        }
        const id = r.id || `f${sizes.size + 1}`;
        const [name, left] = sizes.get(id) ?? [r.name, Number(r.size)];
        sizes.set(id, [name, left - r.content.length]);
        return { file: { id, name, size: r.size }, complete: left === r.content.length };
      },
      removeTicketFile: (r) => {
        calls.removed.push(r.id);
        return {};
      },
      readTicketFile: (r) =>
        r.picture
          ? { content: new Uint8Array([1, 2, 3]), contentType: "image/png" }
          : { content: new TextEncoder().encode(`file ${r.id}`) },
    });
    service(HelpService, {
      readMyTicket: () =>
        create(ReadMyTicketResponseSchema, {
          ticket: { id: "t1", number: "T-1", subject: "s", state: TicketState.OPEN, mine: true },
          messages,
        } as Mine),
      answerMyTicket: (r) => {
        calls.answers.push(r);
        return { id: r.id };
      },
    });
    service(DeskService, {
      readTicket: () =>
        create(ReadTicketResponseSchema, {
          ticket: {
            id: "t1",
            number: "T-1",
            subject: "s",
            state: TicketState.OPEN,
            customerId: "c",
          },
          messages: desk,
          emails: true,
        } as Theirs),
      answerTicket: (r) => {
        calls.desk.push(r);
        return {};
      },
      keepAnswer: () => ({}),
      readTicketSecret: () => {
        calls.secrets++;
        return { secret: "pass  word" };
      },
      readDeskSettings: () => ({ settings: { offered: true, keepYears: 2 }, bytes: 3n << 20n }),
    });
  });
  return { transport, calls };
}

const choose = (...all: File[]) =>
  fireEvent.change(screen.getByLabelText("Files to send", { selector: "input" }), {
    target: { files: all },
  });

describe("files that one adds", () => {
  it("sends them in parts, and with the text", async () => {
    const s = server();
    const { container } = renderWithApi(<Question id="t1" />, s.transport);
    await screen.findByLabelText("Your answer");
    choose(
      new File([new Uint8Array(3 << 20)], "large.log"),
      new File(["x"], "tool.exe"),
      new File(["x"], "other.exe"),
      new File(["abc"], "small.txt"),
    );
    const list = await screen.findByRole("list", { name: "Files to send" });
    expect(await within(list).findByText("small.txt")).toBeVisible();
    expect(within(list).getByText("large.log")).toBeVisible();
    expect(s.calls.parts.map((p) => [p.id, p.name, p.content.length])).toEqual([
      ["", "large.log", 2 << 20],
      ["f1", "", 1 << 20],
      ["", "tool.exe", 1],
      ["", "other.exe", 1],
      ["", "small.txt", 3],
    ]);
    // One that is not taken does not stop the others, and each says why.
    expect(screen.getByText("Tool.exe is not taken: it is a program or a script.")).toBeVisible();
    expect(screen.getByText("Other.exe is not taken: it is a program or a script.")).toBeVisible();
    await expectAccessible(container);
    fireEvent.click(screen.getByRole("button", { name: "Remove large.log" }));
    expect(within(list).queryByText("large.log")).toBeNull();
    await waitFor(() => expect(s.calls.removed).toEqual(["f1"]));

    fireEvent.click(screen.getByRole("button", { name: "Add something secret…" }));
    fireEvent.change(screen.getByLabelText("Something secret"), { target: { value: " pw " } });
    fireEvent.change(screen.getByLabelText("Your answer"), { target: { value: "See there" } });
    fireEvent.click(screen.getByRole("button", { name: "Send" }));
    await waitFor(() => expect(s.calls.answers).toHaveLength(1));
    expect(s.calls.answers[0]).toMatchObject({
      text: "See there",
      fileIds: ["f2"],
      secret: " pw ",
    });
    // Then the form is empty, or the next answer would have them, too.
    await waitFor(() => expect(screen.getByLabelText("Your answer")).toHaveValue(""));
    expect(screen.queryByText("small.txt")).toBeNull();
    fireEvent.change(screen.getByLabelText("Your answer"), { target: { value: "And" } });
    fireEvent.click(screen.getByRole("button", { name: "Send" }));
    await waitFor(() => expect(s.calls.answers).toHaveLength(2));
    expect(s.calls.answers[1]).toMatchObject({ fileIds: [], secret: "" });
  });

  it("takes a picture from the clipboard, and ten at the most", async () => {
    const s = server();
    renderWithApi(<Question id="t1" />, s.transport);
    const text = await screen.findByLabelText("Your answer");
    fireEvent.paste(text, { clipboardData: { files: [new File(["p"], "image.png")] } });
    expect(await screen.findByText("image.png")).toBeVisible();
    choose(...Array.from({ length: 11 }, (_, i) => new File(["x"], `${i}.txt`)));
    expect(await screen.findByText("Ten files with a message are the most.")).toBeVisible();
    expect(s.calls.parts).toHaveLength(10);
  });

  it("sends nothing before all of a file is there", async () => {
    const s = server();
    renderWithApi(<Question id="t1" />, s.transport);
    fireEvent.change(await screen.findByLabelText("Your answer"), { target: { value: "x" } });
    const slow = new File(["abc"], "slow.txt");
    let goes = () => {};
    const waits = new Promise<void>((done) => {
      goes = done;
    });
    slow.slice = () =>
      ({ arrayBuffer: () => waits.then(() => new Uint8Array([1, 2, 3]).buffer) }) as Blob;
    choose(slow);
    expect(await screen.findByText("slow.txt: 0 %")).toBeVisible();
    expect(screen.getByRole("button", { name: "Send" })).toBeDisabled();
    goes();
    await waitFor(() => expect(screen.getByRole("button", { name: "Send" })).toBeEnabled());
    fireEvent.click(screen.getByRole("button", { name: "Send" }));
    await waitFor(() => expect(s.calls.answers[0]?.fileIds).toEqual(["f1"]));
  });

  it("takes back what is secret", async () => {
    const s = server();
    renderWithApi(<Question id="t1" />, s.transport);
    fireEvent.click(await screen.findByRole("button", { name: "Add something secret…" }));
    fireEvent.change(screen.getByLabelText("Something secret"), { target: { value: "pw" } });
    fireEvent.click(screen.getByRole("button", { name: "Nothing secret" }));
    fireEvent.change(screen.getByLabelText("Your answer"), { target: { value: "x" } });
    fireEvent.click(screen.getByRole("button", { name: "Send" }));
    await waitFor(() => expect(s.calls.answers[0]?.secret).toBe(""));
  });
});

const all = [
  { id: "a", name: "screen.png", size: 2048n, state: TicketFileState.CLEAN, picture: true },
  { id: "b", name: "notes.txt", size: 5n, state: TicketFileState.UNSEEN },
  { id: "c", name: "new.pdf", size: 5n, state: TicketFileState.WAITS, picture: true },
  { id: "d", name: "bad.doc", size: 5n, state: TicketFileState.HARMFUL, virus: "Eicar" },
  { id: "e", name: "old.txt", size: 5n, state: TicketFileState.GONE },
];

describe("files in a ticket", () => {
  it("shows pictures, saves the rest, and says what is missing", async () => {
    const save = vi.spyOn(files, "saveFile").mockImplementation(() => undefined);
    const s = server([{ id: "m1", text: "t", at, files: all, leftOut: ["x.exe (a program)"] }]);
    const { container } = renderWithApi(<Question id="t1" />, s.transport);
    const list = await screen.findByRole("list", { name: "Files" });
    const items = within(list).getAllByRole("listitem");
    const picture = await within(items[0] as HTMLElement).findByRole("img", { name: "screen.png" });
    expect(picture).toHaveAttribute("src", "data:image/png;base64,AQID");
    expect(items[0]).toHaveTextContent("screen.png2.0 KiB");
    expect(items[1]).toHaveTextContent("Nobody has looked at it for viruses.");
    expect(items[2]).toHaveTextContent("A server looks at it for viruses.");
    expect(items[3]).toHaveTextContent(
      "It was harmful, and is deleted. The scanner calls it Eicar.",
    );
    expect(items[4]).toHaveTextContent("Deleted, half a year after");
    expect(screen.getByText("Not taken: x.exe (a program).")).toBeVisible();
    // Only what is there can be had.
    expect(within(list).getAllByRole("button", { name: /^Save/ })).toHaveLength(2);
    expect(within(list).getAllByRole("img")).toHaveLength(1);
    await expectAccessible(container);
    fireEvent.click(screen.getByRole("button", { name: "Show screen.png large" }));
    expect(screen.getByRole("button", { name: "Show screen.png small" })).toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: "Save notes.txt" }));
    await waitFor(() => expect(save).toHaveBeenCalledTimes(1));
    expect(save.mock.calls[0]?.[0]).toBe("notes.txt");
    expect(save.mock.calls[0]?.[1]).toBe("application/octet-stream");
  });

  it("says what became of something secret", async () => {
    const s = server([
      { id: "m1", text: "a", at, hadSecret: true, secretThere: true },
      { id: "m2", text: "b", at, hadSecret: true },
    ]);
    renderWithApi(<Question id="t1" />, s.transport);
    expect(await screen.findByText(/It is erased when the question is closed\.$/)).toBeVisible();
    expect(screen.getByText("You sent something secret with it. It is erased.")).toBeVisible();
  });
});

describe("the staff", () => {
  const show = (canAnswer: boolean) => {
    const s = server(
      [],
      [
        {
          id: "m1",
          kind: TicketMessageKind.CUSTOMER,
          name: "Anna",
          text: "t",
          at,
          files: all.slice(1, 2),
          hadSecret: true,
          secretThere: true,
        },
        { id: "m2", kind: TicketMessageKind.CUSTOMER, text: "u", at, hadSecret: true },
      ],
      canAnswer ? deskWorker : ["support.read"],
    );
    const { container } = renderWithApi(
      <StepUpProvider>
        <DeskTicket id="t1" myId="u1" onSent={async () => undefined} />
      </StepUpProvider>,
      s.transport,
    );
    return { ...s, container };
  };

  it("reads something secret with a click, and answers with files", async () => {
    const s = show(true);
    const button = await screen.findByRole("button", { name: "Show it, which the log notes" });
    expect(s.calls.secrets).toBe(0);
    fireEvent.click(button);
    expect(await screen.findByText("pass word")).toBeVisible();
    await expectAccessible(s.container);
    fireEvent.click(screen.getByRole("button", { name: "Hide it" }));
    expect(screen.queryByText("pass word")).toBeNull();
    expect(s.calls.secrets).toBe(1);
    expect(screen.getByText("Something secret came with it. It is erased.")).toBeVisible();

    choose(new File(["x"], "how.pdf"));
    await screen.findByText("how.pdf");
    fireEvent.change(screen.getByLabelText("Text"), { target: { value: "Here" } });
    fireEvent.click(screen.getByRole("button", { name: "Send" }));
    await waitFor(() => expect(s.calls.desk).toHaveLength(1));
    expect(s.calls.desk[0]).toMatchObject({ text: "Here", fileIds: ["f1"] });
    await waitFor(() => expect(screen.queryByText("how.pdf")).toBeNull());
  });

  it("does not show it to those who only read", async () => {
    show(false);
    expect(await screen.findByText(/It is erased when the ticket is closed\.$/)).toBeVisible();
    expect(screen.queryByRole("button", { name: /^Show it/ })).toBeNull();
    expect(screen.getByRole("button", { name: "Save notes.txt" })).toBeVisible();
  });

  it("knows how much there is, and that nobody looks for viruses", async () => {
    renderWithApi(<DeskSettings />, server().transport);
    expect(await screen.findByText(/^Files and whole emails take 3.0 MiB/)).toBeVisible();
    expect(screen.getByText(/^No server looks at files for viruses/)).toBeVisible();
  });
});
