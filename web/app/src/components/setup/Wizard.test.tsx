// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  AiProvider,
  BackupTarget,
  CheckResult,
  FinishSetupResponseSchema,
  GetSetupResponseSchema,
  HostingModel,
  Nameservers,
  Purpose,
  type SaveSetupRequest,
  SaveSetupResponseSchema,
  type Setup,
  SetupIssueSchema,
  SetupSchema,
  SetupService,
  SetupStep,
} from "@innkeeper/api";
import { fireEvent, screen, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { Wizard } from "./Wizard.tsx";

const detected = {
  hostname: "host1.example.com",
  addresses: [{ ip: "203.0.113.5", public: true }],
};

type Init = Exclude<MessageInitShape<typeof SetupSchema>, { $typeName: unknown }>;

/** A server that keeps what is saved, and misses what issues says. */
function server(
  initial: Init = {},
  issues: (s: Setup) => { step: SetupStep; message: string }[] = () => [],
) {
  let setup = create(SetupSchema, { detected, localServer: { name: "fra-1" }, ...initial });
  const saved: SaveSetupRequest[] = [];
  const finished = vi.fn();
  const fails = { with: "" };
  const transport = createRouterTransport(({ service }) => {
    service(SetupService, {
      getSetup: () => create(GetSetupResponseSchema, { setup }),
      getInstallation: () => ({}),
      saveSetup: (req) => {
        if (fails.with) throw new ConnectError(fails.with, Code.InvalidArgument);
        saved.push(req);
        setup = create(SetupSchema, { ...setup, answers: req.answers });
        setup.issues = issues(setup).map((i) => create(SetupIssueSchema, i));
        return create(SaveSetupResponseSchema, { setup });
      },
      checkEmail: () => ({
        checks: [{ id: "port25", result: CheckResult.FAILURE, message: "Port 25 seems blocked." }],
      }),
      finishSetup: () => {
        finished();
        setup = create(SetupSchema, { ...setup, finishedAt: timestampFromDate(new Date()) });
        return create(FinishSetupResponseSchema, { setup });
      },
    });
  });
  return { transport, saved, finished, fails };
}

const asks = (name: string) => screen.findByRole("heading", { level: 1, name });
const goOn = (name = "Go on") => fireEvent.click(screen.getByRole("button", { name }));
const list = () => within(screen.getByRole("navigation", { name: "The questions" }));

describe("Wizard", () => {
  it("asks for one's own server four things, and two of them can wait", async () => {
    const { transport, saved, finished } = server();
    const { container } = renderWithApi(<Wizard />, transport);
    await asks("What is this server for?");
    expect(screen.getByRole("button", { name: "Go on" })).toBeDisabled();
    fireEvent.click(screen.getByLabelText("My own sites and apps"));
    expect(screen.getByText("Question 1 of 4")).toBeInTheDocument();
    await expectAccessible(container);
    goOn();

    // How many servers, nobody is asked who does not sell.
    await asks("What is it called?");
    expect(saved[0]?.answers).toMatchObject({
      purpose: Purpose.OWN,
      hostingModel: HostingModel.SINGLE,
      done: [SetupStep.PURPOSE, SetupStep.HOSTING_MODEL],
    });
    expect(list().getByRole("button", { name: /What it is for/ })).toHaveTextContent(
      "Your own sites",
    );
    expect(screen.getByLabelText("Host name")).toHaveValue("host1.example.com");
    expect(screen.getByLabelText("Public IPv4 address")).toHaveValue("203.0.113.5");
    expect(screen.getByLabelText("An external DNS provider")).toBeChecked();
    // What this server does is all of it, unless somebody looks.
    expect(screen.getByLabelText("Control plane")).toBeDisabled();
    await expectAccessible(container);
    goOn();

    await asks("How does it write to you?");
    await expectAccessible(container);
    goOn("Ask me later");
    await asks("Where do backups go?");
    expect(saved[2]?.answers?.email?.host).toBe("");
    expect(list().getByRole("button", { name: /Emails/ })).toHaveTextContent("Emails Later");

    expect(screen.getByRole("button", { name: "Finish" })).toBeDisabled();
    fireEvent.click(screen.getByLabelText("A disk of this server"));
    expect(screen.getByLabelText("Directory")).toHaveValue("/var/backups/innkeeper");
    await expectAccessible(container);
    goOn("Try it, and finish");
    await asks("The lights are on");
    expect(finished).toHaveBeenCalledTimes(1);
    expect(saved[3]?.answers).toMatchObject({
      backups: { target: BackupTarget.LOCAL, localPath: "/var/backups/innkeeper" },
      ai: { provider: AiProvider.NONE },
    });
    expect(saved[3]?.answers?.done).toContain(SetupStep.AI);
    expect(
      screen.getByText("fra-1 is ready for its first website. Three things can wait until later."),
    ).toBeVisible();
    const left = within(screen.getByRole("region", { name: "Left for later" }));
    expect(left.getByRole("link", { name: "Take the recovery kit" })).toHaveAttribute(
      "href",
      "/console/settings#backups",
    );
    expect(left.getByText("Nobody hears of it if something breaks")).toBeVisible();
    expect(left.getByText("There is no language model")).toBeVisible();
    expect(screen.getByRole("link", { name: "Add a website" })).toHaveAttribute("href", "/panel");
    await expectAccessible(container);
  });

  it("asks a host six things, and who sells can wait, too", async () => {
    const { transport, saved } = server();
    renderWithApi(<Wizard />, transport);
    await asks("What is this server for?");
    fireEvent.click(screen.getByLabelText("A hosting business"));
    expect(screen.getByText("Question 1 of 6")).toBeInTheDocument();
    goOn();
    await asks("How many servers will there be?");
    expect(screen.getByLabelText("Only this one")).toBeChecked();
    fireEvent.click(screen.getByLabelText("Several, in time"));
    goOn();
    await asks("What is it called?");
    expect(saved[1]?.answers?.hostingModel).toBe(HostingModel.SHARED);
    goOn();
    await asks("How does it write to you?");
    goOn("Ask me later");
    await asks("Where do backups go?");
    goOn("Ask me later");
    await asks("Who sells?");
    expect(saved.at(-1)?.answers?.backups?.target).toBe(BackupTarget.NONE);
    // What was typed is not kept: it would be half an answer.
    fireEvent.change(screen.getByLabelText("Legal name"), { target: { value: "Nord" } });
    goOn("Ask me later");
    await asks("The lights are on");
    expect(saved.at(-1)?.answers?.business?.legalName).toBe("");
    expect(screen.getByRole("link", { name: "Say who sells" })).toBeVisible();
    expect(screen.getByRole("link", { name: "Choose a place" })).toBeVisible();
  });

  it("lets clients in without asking for a second server", async () => {
    const { transport, saved } = server();
    renderWithApi(<Wizard />, transport);
    await asks("What is this server for?");
    fireEvent.click(screen.getByLabelText("The sites of my clients"));
    goOn();
    await asks("What is it called?");
    expect(saved[0]?.answers).toMatchObject({
      purpose: Purpose.OWN,
      hostingModel: HostingModel.SHARED,
    });
  });

  it("goes on where it was left, and back to any of them", async () => {
    const { transport, saved, fails } = server({
      answers: {
        purpose: Purpose.OWN,
        hostingModel: HostingModel.SINGLE,
        done: [SetupStep.PURPOSE, SetupStep.HOSTING_MODEL],
      },
    });
    renderWithApi(<Wizard />, transport);
    await asks("What is it called?");
    fireEvent.click(list().getByRole("button", { name: /Emails/ }));
    await asks("How does it write to you?");
    fireEvent.click(screen.getByRole("button", { name: "Run the checks" }));
    expect(await screen.findByText("Port 25 seems blocked.")).toBeInTheDocument();
    fireEvent.change(screen.getByLabelText("Relay"), { target: { value: "mail.example.com" } });
    fireEvent.change(screen.getByLabelText("User name"), { target: { value: "me" } });
    fireEvent.change(screen.getByLabelText("Password"), { target: { value: "secret" } });
    fails.with = "Sender: enter an email address";
    goOn();
    expect(await screen.findByRole("alert")).toHaveTextContent("Sender: enter an email address.");
    fails.with = "";
    goOn();
    await asks("Where do backups go?");
    expect(saved[0]?.secrets?.smtpPassword).toBe("secret");
    expect(list().getByRole("button", { name: /Emails/ })).toHaveTextContent(
      "Through mail.example.com",
    );
    // What is missing is asked before the end.
    fireEvent.click(screen.getByLabelText("Nowhere"));
    goOn("Finish");
    await asks("What is it called?");
  });

  it("says what is missing before it ends", async () => {
    const { transport, finished } = server(
      {
        answers: {
          purpose: Purpose.OWN,
          hostingModel: HostingModel.SINGLE,
          identity: { nameservers: Nameservers.EXTERNAL },
          backups: { target: BackupTarget.NONE },
          done: [1, 2, 3, 4, 5, 6],
        },
      },
      () => [{ step: SetupStep.IDENTITY, message: "Enter at least one public address." }],
    );
    renderWithApi(<Wizard />, transport);
    await asks("All of it is answered");
    fireEvent.click(list().getByRole("button", { name: /Backups/ }));
    await asks("Where do backups go?");
    goOn("Finish");
    await asks("What is it called?");
    expect(screen.getByRole("alert")).toHaveTextContent("Enter at least one public address.");
    expect(finished).not.toHaveBeenCalled();
  });

  it("turns on the lights when a file has answered all of it", async () => {
    const { transport, finished } = server({
      answers: {
        purpose: Purpose.COMMERCIAL,
        hostingModel: HostingModel.SINGLE,
        identity: { hostname: "host1.example.com", publicIpv4: "203.0.113.5" },
        email: { host: "mail.example.com", sender: "a@example.com" },
        backups: { target: BackupTarget.S3 },
        business: { legalName: "Nord GmbH" },
        ai: { provider: AiProvider.MISTRAL },
        done: [1, 2, 3, 4, 5, 6, 7, 8],
      },
    });
    const { container } = renderWithApi(<Wizard />, transport);
    await asks("All of it is answered");
    expect(list().getByRole("button", { name: /Who sells/ })).toHaveTextContent("Nord GmbH");
    await expectAccessible(container);
    goOn("Turn on the lights");
    await asks("The lights are on");
    expect(finished).toHaveBeenCalledTimes(1);
    expect(screen.queryByText("There is no language model")).toBeNull();
    expect(screen.getByRole("link", { name: "Look at who sells" })).toBeVisible();
    // Nothing of it is asked again.
    expect(list().queryByRole("button")).toBeNull();
  });

  it.each([
    ["panel.example.com", /only the installer changes it/],
    ["panel.203-0-113-5.sslip.io", /a name of the free service/],
    ["", /through an SSH tunnel/],
  ])("says where the panel is: %s", async (panelDomain, text) => {
    const { transport } = server({ answers: { identity: { panelDomain } } });
    renderWithApi(<Wizard />, transport);
    await asks("What is this server for?");
    fireEvent.click(list().getByRole("button", { name: /What it is called/ }));
    expect(await screen.findByText(text)).toBeInTheDocument();
  });
});
