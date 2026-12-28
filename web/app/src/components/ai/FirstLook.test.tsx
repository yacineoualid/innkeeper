// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import { DeskAiService, TicketSchema, type TicketSummarySchema, TicketTopic } from "@innkeeper/api";
import { fireEvent, screen, waitFor } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { FirstLookLine, languageName, OtherTopic, Summary } from "./FirstLook.tsx";

const none = createRouterTransport(() => {});
const ticket = (more: MessageInitShape<typeof TicketSchema>) =>
  create(TicketSchema, { id: "t1", topic: TicketTopic.TROUBLE, ...more });

describe("the first look at a ticket", () => {
  it("is a line that says who says it", async () => {
    const { container } = renderWithApi(
      <FirstLookLine
        ticket={ticket({
          firstLook: { line: "The shop is down.", language: "fr", urgent: "tout de suite" },
        })}
      />,
      none,
    );
    expect(await screen.findByText(/The shop is down/)).toHaveTextContent(
      "A language model says: The shop is down. (in French, sounds urgent: “tout de suite”)",
    );
    await expectAccessible(container);
    expect(languageName("no such")).toBe("no such");
  });

  it("offers another kind of question, and changes nothing by itself", async () => {
    const chosen: TicketTopic[] = [];
    const look = { line: "x", topic: TicketTopic.BILLING };
    const onTopic = async (t: TicketTopic) => chosen.push(t);
    const { unmount } = renderWithApi(
      <OtherTopic ticket={ticket({ firstLook: look })} onTopic={onTopic} />,
      none,
    );
    expect(await screen.findByText(/It seems to be about “Bills and contracts”/)).toBeVisible();
    expect(chosen).toEqual([]);
    fireEvent.click(screen.getByRole("button", { name: "File it there" }));
    await waitFor(() => expect(chosen).toEqual([TicketTopic.BILLING]));
    unmount();
    renderWithApi(
      <OtherTopic
        ticket={ticket({ topic: TicketTopic.BILLING, firstLook: look })}
        onTopic={onTopic}
      />,
      none,
    );
    await new Promise((resolve) => setTimeout(resolve, 20));
    expect(screen.queryByRole("button")).toBeNull();
  });
});

describe("the summary of a ticket", () => {
  function server(on: boolean) {
    let summary: MessageInitShape<typeof TicketSummarySchema> | undefined;
    let asked = 0;
    return createRouterTransport(({ service }) => {
      service(DeskAiService, {
        readDeskAi: () => ({ on }),
        readTicketSummary: () => ({ summary }),
        sumTicketUp: () => {
          asked++;
          if (asked === 1) throw new ConnectError("it took too long", Code.DeadlineExceeded);
          summary = { asked: "Anna wants her shop back.", done: ["The host looked."], open: [] };
          return { summary };
        },
      });
    });
  }

  it("comes with a click", async () => {
    const { container } = renderWithApi(<Summary ticketId="t1" messages={5} />, server(true));
    fireEvent.click(await screen.findByRole("button", { name: "Sum it up" }));
    expect(await screen.findByText("It took too long.")).toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: "Sum it up" }));
    expect(await screen.findByText("Anna wants her shop back.")).toBeVisible();
    expect(screen.getByText("The host looked.")).toBeVisible();
    expect(screen.queryByText("Open")).toBeNull();
    await expectAccessible(container);
  });

  it.each([
    [4, true],
    [5, false],
  ])("is not offered for %d messages if AI is on: %s", async (messages, on) => {
    renderWithApi(<Summary ticketId="t1" messages={messages} />, server(on));
    await new Promise((resolve) => setTimeout(resolve, 20));
    expect(screen.queryByRole("button")).toBeNull();
  });
});
