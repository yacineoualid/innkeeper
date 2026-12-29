// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  AccountService,
  AuthService,
  BeginVerificationResponseSchema,
  FinishVerificationResponseSchema,
  StepUpRequiredSchema,
} from "@innkeeper/api";
import { Dialog } from "@innkeeper/ui";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { useState } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { StepUpCancelled } from "../lib/stepup.ts";
import { StepUpProvider, useStepUp } from "./StepUp.tsx";
import {
  expectAccessible,
  fakeAssertion,
  fakePasskeys,
  fakeRegistration,
  renderWithApi,
} from "./test-utils.tsx";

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

  it("lets somebody make their first passkey who came from a program without one", async () => {
    const credentials = fakePasskeys();
    credentials.create.mockResolvedValue(fakeRegistration());
    const finish = vi.fn();
    let hasPasskey = false;
    const action = vi.fn().mockRejectedValueOnce(stepUpError()).mockResolvedValueOnce("done");
    renderWithApi(
      <StepUpProvider>
        <Harness action={action} />
      </StepUpProvider>,
      createRouterTransport(({ service }) => {
        service(AuthService, { getCurrentUser: () => ({ cameFrom: "WHMCS", hasPasskey }) });
        service(AccountService, {
          beginFirstPasskey: () => ({
            ceremonyId: "f1",
            creationOptionsJson: JSON.stringify({ challenge: "AQID", user: { id: "AQID" } }),
          }),
          finishAddPasskey: (req) => {
            finish(req.ceremonyId);
            hasPasskey = true;
            return {};
          },
        });
      }),
    );
    fireEvent.click(await screen.findByRole("button", { name: "Run" }));
    const dialog = await screen.findByRole("dialog", { name: "Make a passkey first" });
    await expectAccessible();
    fireEvent.click(within(dialog).getByRole("button", { name: "Make your passkey" }));
    expect(await screen.findByText("Outcome: done")).toBeInTheDocument();
    expect(finish).toHaveBeenCalledExactlyOnceWith("f1");
    expect(credentials.get).not.toHaveBeenCalled();
    expect(action).toHaveBeenCalledTimes(2);
  });

  it("opens above the dialog that led to it", async () => {
    const credentials = fakePasskeys();
    credentials.get.mockResolvedValue(fakeAssertion());
    const action = vi.fn().mockRejectedValueOnce(stepUpError()).mockResolvedValueOnce("done");
    renderWithApi(
      <StepUpProvider>
        <Dialog open title="Are you sure?">
          <Harness action={action} />
        </Dialog>
      </StepUpProvider>,
      server(),
    );
    fireEvent.click(await screen.findByRole("button", { name: "Run" }));
    // A dialog hides what is behind it from everybody, so this one must not be.
    const dialog = await screen.findByRole("dialog", { name: "Confirm it is you" });
    const use = within(dialog).getByRole("button", { name: "Use passkey" });
    expect(use).toHaveFocus();
    expect(screen.queryByRole("dialog", { name: "Are you sure?" })).toBeNull();
    fireEvent.click(use);
    expect(await screen.findByText("Outcome: done")).toBeInTheDocument();
    expect(screen.getByRole("dialog", { name: "Are you sure?" })).toBeVisible();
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
