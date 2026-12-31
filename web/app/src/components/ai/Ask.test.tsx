// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  AiProvider,
  AiSchema,
  AiService,
  type AskRequest,
  AskResponseSchema,
  Exchanged_Kind,
  QuestionKind,
  QuestionState,
  type SetAiRequest,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { StepUpProvider } from "../StepUp.tsx";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { AiSettingsCard } from "./AiSettingsCard.tsx";
import { Ask } from "./Ask.tsx";
import { QuestionsCard } from "./Questions.tsx";

const ready: MessageInitShape<typeof AiSchema> = {
  provider: AiProvider.MISTRAL,
  ready: true,
  model: "large",
  spent: 420_000n,
  settings: { inputPrice: 4_000_000n, outputPrice: 20_000_000n, monthlyBudget: 10_000_000n },
};

type Part = MessageInitShape<typeof AskResponseSchema>["part"];

function renderAsk(answer: (req: AskRequest, signal: AbortSignal) => AsyncIterable<Part>) {
  const asked: AskRequest[] = [];
  const transport = createRouterTransport(({ service }) => {
    service(AiService, {
      async *ask(req, context) {
        asked.push(req);
        for await (const part of answer(req, context.signal)) {
          yield create(AskResponseSchema, { part });
        }
      },
    });
  });
  const view = renderWithApi(<Ask ai={create(AiSchema, ready)} />, transport);
  return { asked, ...view };
}

const ask = (text: string) => {
  fireEvent.change(screen.getByLabelText("Question"), { target: { value: text } });
  fireEvent.click(screen.getByRole("button", { name: "Ask" }));
};

describe("Ask", () => {
  it("shows an answer as it is written, and what was looked at", async () => {
    let go = () => {};
    const { asked, container } = renderAsk(async function* (req) {
      yield { case: "begun", value: { conversationId: "c1", questionId: "q1" } };
      if (req.conversationId) {
        yield { case: "text", value: "Yes." };
        yield { case: "ended", value: { cost: 0n, spent: 0n } };
        return;
      }
      yield { case: "looks", value: { id: "l1", title: "The log of shop" } };
      yield { case: "looks", value: { id: "l2", title: "The servers" } };
      yield {
        case: "saw",
        value: { id: "l1", text: '{"lines":["PHP Fatal error"]}', failed: false },
      };
      yield { case: "saw", value: { id: "l2", text: "Your role does not allow it", failed: true } };
      yield { case: "text", value: "The log says **no memory**.\n\n```\nfree " };
      await new Promise<void>((resolve) => {
        go = resolve;
      });
      yield { case: "text", value: "-m\n```\nSee [this](https://evil.test/)." };
      yield { case: "ended", value: { cost: 30_000n, spent: 450_000n } };
    });
    await screen.findByLabelText("Question");
    ask("Why is shop slow?");
    const turn = await screen.findByRole("article", { name: "Why is shop slow?" });
    expect(await within(turn).findByText("no memory")).toBeInTheDocument();
    expect(turn).toHaveAttribute("aria-busy", "true");
    expect(within(turn).getByText(/Looked at: The log of shop/)).toBeInTheDocument();
    expect(within(turn).getByText(/Could not look at: The servers/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Ask" })).toBeNull();
    go();
    expect(await within(turn).findByText("Answered for $0.03.")).toBeInTheDocument();
    expect(within(turn).getByText("free -m")).toBeInTheDocument();
    expect(within(turn).getByText("Read it before you run it.", { exact: false })).toBeVisible();
    // An answer leads nowhere.
    expect(within(turn).queryByRole("link")).toBeNull();
    expect(turn).toHaveTextContent("See this (https://evil.test/).");
    expect(turn).toHaveTextContent("PHP Fatal error");
    await expectAccessible(container);

    ask("Is it bad?");
    await screen.findByText("Yes.");
    expect(asked.map((a) => [a.conversationId, a.question])).toEqual([
      ["", "Why is shop slow?"],
      ["c1", "Is it bad?"],
    ]);
    fireEvent.click(await screen.findByRole("button", { name: "Begin a new conversation" }));
    expect(screen.queryByRole("article")).toBeNull();
    ask("Again?");
    await waitFor(() => expect(asked[2]?.conversationId).toBe(""));
  });

  it("says why there is no answer", async () => {
    renderAsk(async function* () {
      yield { case: "begun", value: { conversationId: "c1", questionId: "q1" } };
      throw new ConnectError("this month's budget for AI is used up", Code.ResourceExhausted);
    });
    await screen.findByLabelText("Question");
    fireEvent.click(screen.getByRole("button", { name: "Is anything wrong right now?" }));
    const field = screen.getByLabelText("Question");
    expect(field).toHaveValue("Is anything wrong right now?");
    fireEvent.keyDown(field, { key: "Enter" });
    expect(await screen.findByText(/budget for AI is used up/i)).toBeInTheDocument();
  });

  it("stops when somebody says so", async () => {
    const ended = vi.fn();
    renderAsk(async function* (_, signal) {
      yield { case: "text", value: "Well" };
      await new Promise((resolve) => signal.addEventListener("abort", resolve));
      ended();
    });
    await screen.findByLabelText("Question");
    ask("Tell me everything");
    await screen.findByText("Well");
    fireEvent.click(screen.getByRole("button", { name: "Stop" }));
    expect(await screen.findByText("Stopped.")).toBeInTheDocument();
    await waitFor(() => expect(ended).toHaveBeenCalled());
  });
});

function renderSettings(ai: MessageInitShape<typeof AiSchema>, canManage = true) {
  const saved: SetAiRequest[] = [];
  const transport = createRouterTransport(({ service }) => {
    service(AiService, {
      getAi: () => ({ ai }),
      listModels: () => ({
        models: [
          { id: "large", name: "Large 3" },
          { id: "small", name: "Small" },
        ],
      }),
      setAi: (req) => {
        saved.push(req);
        return { ai };
      },
      tryAi: () => ({ answer: "Hello.", milliseconds: 1200, cost: 6000n }),
    });
  });
  const view = renderWithApi(
    <StepUpProvider>
      <AiSettingsCard canManage={canManage} />
    </StepUpProvider>,
    transport,
  );
  return { saved, ...view };
}

describe("AiSettingsCard", () => {
  it("chooses a model, its price and a budget", async () => {
    const { saved, container } = renderSettings({
      provider: AiProvider.MISTRAL,
      missing: "nobody has chosen a model yet",
      settings: { monthlyBudget: 10_000_000n },
    });
    expect(await screen.findByText(/nobody has chosen a model yet/)).toBeInTheDocument();
    fireEvent.click(
      screen.getByRole("button", { name: /^(Change the|Choose a) model and its costs$/ }),
    );
    await screen.findByRole("option", { name: "Large 3" });
    fireEvent.change(screen.getByLabelText("Model"), { target: { value: "large" } });
    fireEvent.change(screen.getByLabelText("A million tokens read, in $"), {
      target: { value: "2,5" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText(/Enter an amount in dollars/)).toBeInTheDocument();
    expect(saved).toHaveLength(0);
    expect(screen.getByRole("link", { name: "its page of prices" })).toHaveAttribute(
      "href",
      "https://mistral.ai/pricing",
    );
    await expectAccessible(container);
    fireEvent.change(screen.getByLabelText("A million tokens written, in $"), {
      target: { value: "10" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(saved).toHaveLength(1));
    expect(saved[0]).toMatchObject({
      model: "large",
      settings: {
        inputPrice: 2_500_000n,
        outputPrice: 10_000_000n,
        monthlyBudget: 10_000_000n,
        sendPeople: false,
      },
    });
  });

  it("asks for no price of one's own model", async () => {
    const { saved } = renderSettings({ provider: AiProvider.OPENAI_COMPATIBLE, settings: {} });
    fireEvent.click(
      await screen.findByRole("button", { name: /^(Change the|Choose a) model and its costs$/ }),
    );
    await screen.findByRole("option", { name: "Small" });
    fireEvent.change(screen.getByLabelText("Model"), { target: { value: "small" } });
    expect(screen.queryByLabelText("Budget for a month, in $")).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(saved[0]?.model).toBe("small"));
  });

  it("tries it", async () => {
    renderSettings(ready);
    fireEvent.click(await screen.findByRole("button", { name: "Try it" }));
    expect(
      await screen.findByText("It answered after 1.2 seconds, for less than $0.01: Hello."),
    ).toBeInTheDocument();
    expect(screen.getByText("$0.42 of $10.00")).toBeInTheDocument();
  });

  it("is not there without a provider, and changes nothing for others", async () => {
    renderSettings({ provider: AiProvider.NONE });
    await waitFor(() => expect(screen.queryByRole("heading")).toBeNull());
    renderSettings(ready, false);
    await screen.findByText("large");
    expect(screen.queryByRole("button")).toBeNull();
  });
});

describe("QuestionsCard", () => {
  it("shows what went out and what came back", async () => {
    const question = {
      id: "q1",
      kind: QuestionKind.QUESTION,
      state: QuestionState.FAILED,
      by: "Ada",
      about: "Who is [address-1]?",
      model: "large",
      provider: AiProvider.MISTRAL,
      rounds: 2,
      tokensRead: 30n,
      tokensWritten: 15n,
      cost: 420_000n,
      problem: "it took too long",
    };
    const transport = createRouterTransport(({ service }) => {
      service(AiService, {
        listQuestions: (req) =>
          req.beforeId
            ? { questions: [{ ...question, id: "q2", about: "Older" }] }
            : { questions: [question], more: true },
        readQuestion: () => ({
          question,
          exchange: [
            { kind: Exchanged_Kind.QUESTION, text: "Who is [address-1]?" },
            { kind: Exchanged_Kind.LOOK, title: "attacks", text: "{}" },
            { kind: Exchanged_Kind.SEEN, title: "Who was kept out", text: "[secret]" },
          ],
        }),
      });
    });
    const { container } = renderWithApi(<QuestionsCard />, transport);
    expect(await screen.findByText("Who is [address-1]?")).toBeInTheDocument();
    expect(screen.getByText(/Asked by Ada/)).toHaveTextContent("no answer, $0.42");
    expect(screen.getByText("it took too long")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Load older questions" }));
    await screen.findByText("Older");
    await expectAccessible(container);
    fireEvent.click(screen.getByRole("button", { name: "Read all of: Who is [address-1]?" }));
    const dialog = await screen.findByRole("dialog");
    expect(await within(dialog).findByText("What it saw: Who was kept out")).toBeInTheDocument();
    expect(within(dialog).getByText("[secret]")).toBeInTheDocument();
  });

  it("say what ran by itself, and of which tickets all is gone", async () => {
    const at = timestampFromDate(new Date("2026-12-28T10:00:00Z"));
    const transport = createRouterTransport(({ service }) => {
      service(AiService, {
        listQuestions: () => ({
          questions: [
            {
              id: "q1",
              kind: QuestionKind.FIRST_LOOK,
              state: QuestionState.ANSWERED,
              at,
              about: "A new ticket",
              ticketId: "t1",
              ticketNumber: "T-17",
              byItself: true,
            },
            { id: "q2", kind: QuestionKind.DRAFT, state: 2, at, by: "Ada", forgotten: true },
          ],
        }),
      });
    });
    renderWithApi(<QuestionsCard />, transport);
    const [first, second] = await screen.findAllByRole("listitem");
    expect(first).toHaveTextContent(/A new ticketNew ticket read by itself/);
    expect(within(first as HTMLElement).getByRole("link", { name: "Ticket T-17" })).toHaveAttribute(
      "href",
      "/console/support/t1",
    );
    expect(second).toHaveTextContent(/ticket that was deleted.*Answer drafted by Ada/);
    expect(within(second as HTMLElement).queryByRole("button")).not.toBeInTheDocument();
  });
});
