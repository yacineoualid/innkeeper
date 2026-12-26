// SPDX-License-Identifier: AGPL-3.0-only

import type { MessageInitShape } from "@bufbuild/protobuf";
import { createRouterTransport } from "@connectrpc/connect";
import {
  AiProvider,
  type AiSchema,
  AiService,
  Exchanged_Kind,
  QuestionKind,
  QuestionState,
  type SetAiRequest,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { StepUpProvider } from "../StepUp.tsx";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { AiSettingsCard } from "./AiSettingsCard.tsx";
import { QuestionsCard } from "./Questions.tsx";

const ready: MessageInitShape<typeof AiSchema> = {
  provider: AiProvider.MISTRAL,
  ready: true,
  model: "large",
  spent: 420_000n,
  settings: { inputPrice: 4_000_000n, outputPrice: 20_000_000n, monthlyBudget: 10_000_000n },
};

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
    fireEvent.click(screen.getByRole("button", { name: "Change the model and its costs" }));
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
    fireEvent.click(await screen.findByRole("button", { name: "Change the model and its costs" }));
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
});
