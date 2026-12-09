// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  AuthService,
  BeginVerificationResponseSchema,
  FinishVerificationResponseSchema,
  StepUpRequiredSchema,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor } from "@testing-library/react";
import { useState } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { StepUpCancelled } from "../lib/stepup.ts";
import { StepUpProvider, useStepUp } from "./StepUp.tsx";
import { fakeAssertion, fakePasskeys, renderWithApi } from "./test-utils.tsx";

const stepUpError = () =>
  new ConnectError("confirm it is you", Code.PermissionDenied, undefined, [
    { desc: StepUpRequiredSchema, value: {} },
  ]);

function server(finish = vi.fn()) {
  return createRouterTransport(({ service }) => {
    service(AuthService, {
      beginVerification: () =>
        create(BeginVerificationResponseSchema, {
          ceremonyId: "v1",
          requestOptionsJson: JSON.stringify({ challenge: "AQID", userVerification: "required" }),
        }),
      finishVerification: (req) => {
        finish(req);
        return create(FinishVerificationResponseSchema, {});
      },
    });
  });
}

/** Runs action through useStepUp and shows the outcome. */
function Harness({ action }: { action: () => Promise<string> }) {
  const stepUp = useStepUp();
  const [outcome, setOutcome] = useState("");
  async function run() {
    try {
      setOutcome(await stepUp(action));
    } catch (e) {
      setOutcome(e instanceof StepUpCancelled ? "cancelled" : "failed");
    }
  }
  return (
    <>
      <button type="button" onClick={() => void run()}>
        Run
      </button>
      <p>Outcome: {outcome}</p>
    </>
  );
}

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("StepUpProvider", () => {
  it("asks for a passkey, then runs the action again", async () => {
    const credentials = fakePasskeys();
    credentials.get.mockResolvedValue(fakeAssertion());
    const finish = vi.fn();
    const action = vi.fn().mockRejectedValueOnce(stepUpError()).mockResolvedValueOnce("done");
    renderWithApi(
      <StepUpProvider>
        <Harness action={action} />
      </StepUpProvider>,
      server(finish),
    );

    fireEvent.click(await screen.findByRole("button", { name: "Run" }));
    const dialog = await screen.findByRole("dialog", { name: "Confirm it is you" });
    expect(dialog).toBeInTheDocument();
    expect(action).toHaveBeenCalledTimes(1);

    fireEvent.click(screen.getByRole("button", { name: "Use passkey" }));
    expect(await screen.findByText("Outcome: done")).toBeInTheDocument();
    expect(action).toHaveBeenCalledTimes(2);
    expect(finish).toHaveBeenCalledWith(expect.objectContaining({ ceremonyId: "v1" }));
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  });

  it("stops when the person cancels", async () => {
    fakePasskeys();
    const action = vi.fn().mockRejectedValue(stepUpError());
    renderWithApi(
      <StepUpProvider>
        <Harness action={action} />
      </StepUpProvider>,
      server(),
    );

    fireEvent.click(await screen.findByRole("button", { name: "Run" }));
    fireEvent.keyDown(await screen.findByRole("dialog"), { key: "Escape" });
    expect(await screen.findByText("Outcome: cancelled")).toBeInTheDocument();
    expect(action).toHaveBeenCalledTimes(1);
  });

  it("passes other errors through without asking", async () => {
    const action = vi.fn().mockRejectedValue(new ConnectError("no", Code.PermissionDenied));
    renderWithApi(
      <StepUpProvider>
        <Harness action={action} />
      </StepUpProvider>,
      server(),
    );
    fireEvent.click(await screen.findByRole("button", { name: "Run" }));
    await waitFor(() => expect(screen.getByText("Outcome: failed")).toBeInTheDocument());
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  });
});
