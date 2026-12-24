// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { createRouterTransport } from "@connectrpc/connect";
import {
  AiProvider,
  AppliedItemSchema,
  BackupTarget,
  CheckResult,
  CheckSchema,
  FinishSetupResponseSchema,
  GetSetupResponseSchema,
  HostingModel,
  Nameservers,
  Profile,
  Purpose,
  type SaveSetupRequest,
  SaveSetupResponseSchema,
  SecretsSetSchema,
  type Setup,
  SetupIssueSchema,
  SetupSchema,
  SetupService,
  SetupStep,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { renderWithApi } from "../test-utils.tsx";
import { Wizard } from "./Wizard.tsx";

function server(initial: Setup, onSave = vi.fn(), onFinish = vi.fn()) {
  let setup = initial;
  return createRouterTransport(({ service }) => {
    service(SetupService, {
      getSetup: () => create(GetSetupResponseSchema, { setup }),
      getInstallation: () => ({}),
      saveSetup: (req) => {
        onSave(req);
        const answers = req.answers ?? create(SetupSchema).answers;
        if (answers && req.step && !answers.done.includes(req.step)) answers.done.push(req.step);
        setup = create(SetupSchema, { ...setup, answers });
        return create(SaveSetupResponseSchema, { setup });
      },
      checkEmail: () => ({
        checks: [
          create(CheckSchema, {
            id: "port25",
            result: CheckResult.FAILURE,
            message: "Outbound port 25 seems blocked.",
            fix: "Ask your provider to open it.",
          }),
        ],
      }),
      finishSetup: () => {
        onFinish();
        return create(FinishSetupResponseSchema, {
          setup: create(SetupSchema, {
            ...setup,
            profile: Profile.PERSONAL_SERVER,
            finishedAt: timestampFromDate(new Date()),
          }),
          items: [
            create(AppliedItemSchema, { title: "Setup profile", applied: true, detail: "Done." }),
            create(AppliedItemSchema, { title: "Email", detail: "There is no relay." }),
          ],
        });
      },
    });
  });
}

const heading = () => screen.findByRole("heading", { level: 2 });

describe("Wizard", () => {
  it("resumes at the first step not done and saves each step", async () => {
    const onSave = vi.fn();
    const setup = create(SetupSchema, {
      answers: { purpose: Purpose.OWN, done: [SetupStep.PURPOSE] },
    });
    renderWithApi(<Wizard />, server(setup, onSave));
    expect(await heading()).toHaveTextContent("Hosting model");

    fireEvent.click(screen.getByLabelText("Manage only this server"));
    expect(screen.getByText("Personal server")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Save and continue" }));
    await waitFor(() => expect(onSave).toHaveBeenCalledTimes(1));
    const req = onSave.mock.calls[0]?.[0] as SaveSetupRequest;
    expect(req.step).toBe(SetupStep.HOSTING_MODEL);
    expect(req.answers?.hostingModel).toBe(HostingModel.SINGLE);
    expect(req.answers?.identity?.acmeEmail).toBe("");
    expect(req.answers?.ai?.provider).toBe(AiProvider.NONE);
    expect(req.secrets?.aiKey).toBeUndefined();
    await waitFor(async () => expect(await heading()).toHaveTextContent("Roles of this server"));
    expect(screen.getByRole("button", { name: "Hosting model, done" })).toBeInTheDocument();

    // The control role is always on.
    expect(screen.getByLabelText("Control plane")).toBeChecked();
    expect(screen.getByLabelText("Control plane")).toBeDisabled();
  });

  it("ticks a step only when nothing is missing in it", async () => {
    const setup = create(SetupSchema, {
      answers: { purpose: Purpose.OWN, done: [SetupStep.PURPOSE, SetupStep.IDENTITY] },
      issues: [create(SetupIssueSchema, { step: SetupStep.IDENTITY, message: "Enter one." })],
    });
    renderWithApi(<Wizard />, server(setup));
    const steps = await screen.findByRole("navigation", { name: "Setup steps" });
    expect(within(steps).getByRole("button", { name: "Purpose, done" })).toBeInTheDocument();
    expect(within(steps).getByRole("button", { name: "Server identity" })).toBeInTheDocument();
  });

  it.each([
    ["panel.example.com", /only the installer changes it/],
    ["panel.203-0-113-5.sslip.io", /a name of the free service/],
    ["", /through an SSH tunnel/],
  ])("says where the panel is: %s", async (panelDomain, text) => {
    const setup = create(SetupSchema, { answers: { identity: { panelDomain } } });
    renderWithApi(<Wizard />, server(setup));
    const steps = await screen.findByRole("navigation", { name: "Setup steps" });
    fireEvent.click(within(steps).getByRole("button", { name: /Server identity/ }));
    expect(screen.getByText(text)).toBeInTheDocument();
    expect(screen.queryByRole("textbox", { name: "Panel domain" })).toBeNull();
    // Nothing else has to be chosen for DNS.
    expect(screen.getByLabelText("An external DNS provider")).toBeChecked();
  });

  it("asks for business details only for a commercial service", async () => {
    const setup = create(SetupSchema, { answers: { purpose: Purpose.COMMERCIAL } });
    renderWithApi(<Wizard />, server(setup));
    const steps = await screen.findByRole("navigation", { name: "Setup steps" });
    expect(within(steps).getByRole("button", { name: /Business/ })).toBeInTheDocument();
    fireEvent.click(screen.getByLabelText("My own apps and sites"));
    expect(within(steps).queryByRole("button", { name: /Business/ })).toBeNull();
  });

  it("sends a typed key and runs the email checks", async () => {
    const onSave = vi.fn();
    const setup = create(SetupSchema, {
      answers: { purpose: Purpose.OWN, ai: { provider: AiProvider.ANTHROPIC } },
      secrets: create(SecretsSetSchema, { aiKey: false }),
    });
    renderWithApi(<Wizard />, server(setup, onSave));
    const steps = await screen.findByRole("navigation", { name: "Setup steps" });

    fireEvent.click(within(steps).getByRole("button", { name: /Email/ }));
    fireEvent.click(await screen.findByRole("button", { name: "Run the checks" }));
    expect(await screen.findByText("Outbound port 25 seems blocked.")).toBeInTheDocument();
    expect(screen.getByText("Problem")).toBeInTheDocument();

    fireEvent.click(within(steps).getByRole("button", { name: /^\d?AI/ }));
    fireEvent.change(await screen.findByLabelText("API key"), { target: { value: "sk-1" } });
    fireEvent.click(screen.getByRole("button", { name: "Save and continue" }));
    await waitFor(() => expect(onSave).toHaveBeenCalledTimes(1));
    const req = onSave.mock.calls[0]?.[0] as SaveSetupRequest;
    expect(req.step).toBe(SetupStep.AI);
    expect(req.secrets?.aiKey).toBe("sk-1");
    expect(await heading()).toHaveTextContent("Review and finish");
  });

  it("lists what is missing, then finishes", async () => {
    const onFinish = vi.fn();
    const missing = create(SetupSchema, {
      answers: { purpose: Purpose.OWN, done: [SetupStep.PURPOSE, SetupStep.HOSTING_MODEL] },
      issues: [
        create(SetupIssueSchema, { step: SetupStep.IDENTITY, message: "Enter the host name." }),
      ],
    });
    const { unmount } = renderWithApi(<Wizard />, server(missing, vi.fn(), onFinish));
    const steps = await screen.findByRole("navigation", { name: "Setup steps" });
    fireEvent.click(within(steps).getByRole("button", { name: /Review and finish/ }));
    expect(await screen.findByText(/Enter the host name/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Finish setup" })).toBeDisabled();
    unmount();

    const complete = create(SetupSchema, {
      profile: Profile.PERSONAL_SERVER,
      answers: {
        purpose: Purpose.OWN,
        hostingModel: HostingModel.SINGLE,
        identity: { hostname: "host1.example.com", nameservers: Nameservers.EXTERNAL },
        backups: { target: BackupTarget.NONE },
        ai: { provider: AiProvider.NONE },
        done: [
          SetupStep.PURPOSE,
          SetupStep.HOSTING_MODEL,
          SetupStep.ROLES,
          SetupStep.IDENTITY,
          SetupStep.EMAIL,
          SetupStep.BACKUPS,
          SetupStep.AI,
        ],
      },
    });
    renderWithApi(<Wizard />, server(complete, vi.fn(), onFinish));
    expect(await heading()).toHaveTextContent("Review and finish");
    expect(screen.getByText("host1.example.com")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Finish setup" }));
    expect(await screen.findByRole("heading", { name: "Setup is finished" })).toBeInTheDocument();
    expect(onFinish).toHaveBeenCalledTimes(1);
    expect(screen.getByText("Applied")).toBeInTheDocument();
    expect(screen.getByText("Not yet")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Go to the overview" })).toBeInTheDocument();
  });
});
