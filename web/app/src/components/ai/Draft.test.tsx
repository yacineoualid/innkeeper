// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  AiProvider,
  AiSchema,
  AiService,
  DeskAiService,
  type DraftAnswerRequest,
  type DraftAnswerResponseSchema,
  type ReadDeskAiResponseSchema,
  type SetAiUsesRequest,
} from "@innkeeper/api";
import { Rules } from "@innkeeper/ui";
import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { useState } from "react";
import { describe, expect, it } from "vitest";
import { StepUpProvider } from "../StepUp.tsx";
import { Uses } from "../setup/rules/Ai.tsx";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { numbers } from "./AiUses.tsx";
import { useDraft } from "./Draft.tsx";

type Part = MessageInitShape<typeof DraftAnswerResponseSchema>["part"];

function Field({ first }: { first: string }) {
  const [text, setText] = useState(first);
  const draft = useDraft({ ticketId: "t1", text, onText: setText, enabled: true });
  return (
    <>
      <textarea aria-label="Answer" value={text} onChange={(e) => setText(e.target.value)} />
      {draft.button}
      {draft.below}
    </>
  );
}

function renderDraft(
  first: string,
  answer: (signal: AbortSignal) => AsyncIterable<Part>,
  desk: MessageInitShape<typeof ReadDeskAiResponseSchema> = { on: true },
) {
  const asked: DraftAnswerRequest[] = [];
  const transport = createRouterTransport(({ service }) => {
    service(DeskAiService, {
      readDeskAi: () => desk,
      async *draftAnswer(req, context) {
        asked.push(req);
        for await (const part of answer(context.signal)) yield { part };
      },
    });
  });
  const shown = renderWithApi(
    <StepUpProvider>
      <Field first={first} />
    </StepUpProvider>,
    transport,
  );
  return { asked, ...shown };
}

const draft = (
  text: string,
  more: { forStaff?: string; addressesToCheck?: string[] } = {},
): Part => ({
  case: "draft",
  value: { text, ...more },
});
const field = () => screen.getByRole("textbox", { name: "Answer" });

describe("a drafted answer", () => {
  it("goes into the field, with what it looked at beside it", async () => {
    const { asked, container } = renderDraft("", async function* () {
      yield { case: "looks", value: { id: "1", title: "The log of shop" } };
      yield { case: "looks", value: { id: "2", title: "The sites" } };
      yield { case: "saw", value: { id: "1", text: '{"lines":["Out of memory"]}' } };
      yield { case: "saw", value: { id: "2", text: "It took too long.", failed: true } };
      yield draft("Hello Anna", {
        forStaff: "The plugin is old.",
        addressesToCheck: ["https://evil.example/x"],
      });
    });
    fireEvent.click(await screen.findByRole("button", { name: "Draft it for me" }));
    await waitFor(() => expect(field()).toHaveValue("Hello Anna"));
    expect(asked[0]).toMatchObject({ ticketId: "t1", wish: "" });
    expect(screen.getByText("For you alone: The plugin is old.")).toBeInTheDocument();
    expect(screen.getByText(/Read it before you send it/)).toBeInTheDocument();
    // It is to be looked at, and is no link that one clicks by mistake.
    expect(screen.getByText("https://evil.example/x").closest("a")).toBeNull();
    const looks = screen.getByRole("list", { name: "What the model looked at" });
    expect(within(looks).getByText(/Out of memory/)).toBeInTheDocument();
    expect(within(looks).getByText(/Could not look at: The sites/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Put back/ })).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Draft it anew" })).toBeEnabled();
    await expectAccessible(container);
  });

  it("has a button for what the model proposes, and does nothing by itself", async () => {
    const done: string[] = [];
    const transport = createRouterTransport(({ service }) => {
      service(DeskAiService, {
        readDeskAi: () => ({ on: true }),
        async *draftAnswer() {
          yield {
            part: {
              case: "proposal",
              value: { id: "p1", title: "Start the worker mail anew", about: "It is away." },
            },
          };
          yield { part: draft("Hello") };
        },
      });
      service(AiService, {
        doProposed: (r) => {
          done.push(r.id);
          if (done.length === 1) throw new ConnectError("not connected", Code.FailedPrecondition);
          return {};
        },
      });
    });
    const { container } = renderWithApi(
      <StepUpProvider>
        <Field first="" />
      </StepUpProvider>,
      transport,
    );
    fireEvent.click(await screen.findByRole("button", { name: "Draft it for me" }));
    const button = await screen.findByRole("button", { name: "Do it: Start the worker mail anew" });
    expect(field()).toHaveValue("Hello");
    expect(done).toEqual([]);
    await expectAccessible(container);
    fireEvent.click(button);
    expect(await screen.findByText("Not connected.")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: /Do it/ }));
    expect(await screen.findByText(/^Done/)).toBeInTheDocument();
    expect(done).toEqual(["p1", "p1"]);
    expect(screen.queryByRole("button", { name: /Do it/ })).not.toBeInTheDocument();
  });

  it("makes an answer of what somebody has written, and gives that back", async () => {
    let go = () => {};
    const waits = new Promise<void>((resolve) => {
      go = resolve;
    });
    const { asked } = renderDraft("say no", async function* () {
      await waits;
      yield draft("We cannot do that.");
    });
    fireEvent.click(await screen.findByRole("button", { name: "Make an answer of this" }));
    // Somebody goes on writing meanwhile.
    fireEvent.change(field(), { target: { value: "say no, politely" } });
    await act(async () => go());
    await waitFor(() => expect(field()).toHaveValue("We cannot do that."));
    expect(asked[0]?.wish).toBe("say no");
    fireEvent.click(screen.getByRole("button", { name: "Put back what I had written" }));
    expect(field()).toHaveValue("say no, politely");
    expect(screen.queryByText(/Read it before you send it/)).not.toBeInTheDocument();
  });

  it("leaves the field alone if there is no draft", async () => {
    let n = 0;
    renderDraft("mine", async function* () {
      n++;
      if (n === 1) throw new ConnectError("this month's budget is used up", Code.ResourceExhausted);
      if (n === 2) return;
      yield draft("", { forStaff: "Ask them which site it is." });
    });
    const button = await screen.findByRole("button", { name: "Make an answer of this" });
    fireEvent.click(button);
    expect(await screen.findByText("This month's budget is used up.")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Make an answer of this" }));
    expect(await screen.findByText("The draft broke off.")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Make an answer of this" }));
    expect(await screen.findByText("It has no answer to propose.")).toBeInTheDocument();
    expect(field()).toHaveValue("mine");
  });

  it("stops when somebody wants it to", async () => {
    let stopped = false;
    renderDraft("", async function* (signal) {
      yield { case: "looks", value: { id: "1", title: "The log of shop" } };
      await new Promise<void>((resolve) => signal.addEventListener("abort", () => resolve()));
      stopped = true;
    });
    fireEvent.click(await screen.findByRole("button", { name: "Draft it for me" }));
    await screen.findByText(/The log of shop/);
    fireEvent.click(screen.getByRole("button", { name: "Stop" }));
    expect(await screen.findByRole("button", { name: "Draft it for me" })).toBeEnabled();
    await waitFor(() => expect(stopped).toBe(true));
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });

  it("is not there unless somebody turned it on, and says what is missing", async () => {
    const off = renderDraft("", async function* () {}, { on: false });
    await new Promise((resolve) => setTimeout(resolve, 20));
    expect(screen.queryByRole("button")).not.toBeInTheDocument();
    off.unmount();
    renderDraft("", async function* () {}, { on: true, problem: "nobody has chosen a model yet" });
    expect(await screen.findByRole("button", { name: "Draft it for me" })).toBeDisabled();
    expect(screen.getByText(/nobody has chosen a model yet/)).toBeInTheDocument();
  });
});

function renderUses(ai: MessageInitShape<typeof AiSchema>, canManage = true) {
  const sent: SetAiUsesRequest[] = [];
  let now = create(AiSchema, ai);
  const transport = createRouterTransport(({ service }) => {
    service(AiService, {
      getAi: () => ({ ai: now }),
      setAiUses: (req) => {
        sent.push(req);
        now = create(AiSchema, {
          ...ai,
          uses: { atDesk: req.uses?.atDesk, allowedBy: "Ada" },
        } as typeof ai);
        return { ai: now };
      },
    });
  });
  const shown = renderWithApi(
    <StepUpProvider>
      <Rules label="AI">
        <Uses canManage={canManage} />
      </Rules>
    </StepUpProvider>,
    transport,
  );
  return { sent, ...shown };
}

describe("what it does for customers, in the settings", () => {
  const ai: MessageInitShape<typeof AiSchema> = {
    provider: AiProvider.MISTRAL,
    ready: true,
    uses: { ownShare: 3_000_000n, shopNames: true },
  };
  const off = { ...ai, uses: { ownShare: 3_000_000n } };

  it("turns on nothing for customers before both sentences are confirmed", async () => {
    const { sent, container } = renderUses(ai);
    fireEvent.click(
      await screen.findByRole("button", { name: "Change… What it does for your customers" }),
    );
    expect(screen.queryByRole("checkbox")).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("switch", { name: "Draft answers to tickets" }));
    const contract = screen.getByRole("checkbox", { name: /contract with Mistral/ });
    const notice = screen.getByRole("checkbox", { name: /privacy notice says that Mistral/ });
    expect(contract).toBeRequired();
    expect(notice).toBeRequired();
    await expectAccessible(container);
    fireEvent.click(contract);
    fireEvent.click(notice);
    fireEvent.change(screen.getByLabelText("How you write to customers"), {
      target: { value: "We say du." },
    });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(sent).toHaveLength(1));
    expect(sent[0]).toMatchObject({
      contract: true,
      privacyNotice: true,
      // Nobody has touched those.
      uses: { atDesk: true, writing: "We say du.", ownShare: 3_000_000n, shopNames: true },
    });
    expect(await screen.findByText(/It drafts answers to tickets/)).toBeInTheDocument();
  });

  it("reads new tickets with a share of the budget, once both sentences are confirmed", async () => {
    const { sent } = renderUses(off);
    fireEvent.click(
      await screen.findByRole("button", { name: "Change… What it does for your customers" }),
    );
    expect(screen.queryByLabelText(/spend by itself/)).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("switch", { name: "Read each new ticket" }));
    for (const box of screen.getAllByRole("checkbox")) fireEvent.click(box);
    const share = screen.getByLabelText(/spend by itself/);
    expect(share).toHaveValue("3");
    fireEvent.change(share, { target: { value: "much" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText(/Enter an amount in dollars/)).toBeInTheDocument();
    fireEvent.change(share, { target: { value: "1.50" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(sent).toHaveLength(1));
    expect(sent[0]).toMatchObject({
      contract: true,
      uses: { atDesk: false, firstLook: true, ownShare: 1_500_000n },
    });
  });

  it("asks for no confirmation for names in the shop, which have no customers in them", async () => {
    const { sent } = renderUses(off);
    fireEvent.click(
      await screen.findByRole("button", { name: "Change… What it does for your customers" }),
    );
    fireEvent.click(screen.getByRole("switch", { name: /names for a domain/ }));
    expect(screen.queryByRole("checkbox")).not.toBeInTheDocument();
    expect(screen.getByLabelText(/spend by itself/)).toHaveValue("3");
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(sent[0]?.uses).toMatchObject({ shopNames: true, atDesk: false }));
  });

  it("does not ask again, and says how good the drafts are", async () => {
    const { sent } = renderUses({
      ...ai,
      uses: { atDesk: true, allowedBy: "Ada", allowedAt: { seconds: 1_798_279_200n } },
      drafts: { asItWas: 4, changedALittle: 3, changedALot: 2, notUsed: 1 },
    });
    expect(await screen.findByText(/Ada confirmed on .* may go to Mistral/)).toBeInTheDocument();
    expect(screen.getByText(/Of 10 drafts .* 4 went out as they were/)).toBeInTheDocument();
    fireEvent.click(
      screen.getByRole("button", { name: "Change… What it does for your customers" }),
    );
    expect(screen.queryByRole("checkbox")).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("switch", { name: "Draft answers to tickets" }));
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(sent[0]?.uses?.atDesk).toBe(false));
    expect(numbers(undefined)).toMatch(/no drafts yet/);
  });

  it("is only to read for others", async () => {
    renderUses(off, false);
    expect(await screen.findByText("Nothing")).toBeInTheDocument();
    expect(screen.queryByRole("button")).not.toBeInTheDocument();
  });
});
