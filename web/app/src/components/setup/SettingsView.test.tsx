// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  AiProvider,
  BackupService,
  BackupTarget,
  GetSetupResponseSchema,
  HostingModel,
  Profile,
  Purpose,
  type SaveSetupRequest,
  type Setup,
  SetupSchema,
  SetupService,
  SetupStep,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { SettingsView } from "./SettingsView.tsx";

const finished = create(SetupSchema, {
  profile: Profile.PERSONAL_SHARED,
  finishedAt: timestampFromDate(new Date("2026-12-01T10:00:00Z")),
  answers: {
    purpose: Purpose.OWN,
    hostingModel: HostingModel.SHARED,
    identity: { hostname: "host1.example.com" },
    ai: { provider: AiProvider.NONE },
  },
});

function api(setup: Setup, onSave = vi.fn()) {
  return createRouterTransport(({ service }) => {
    service(SetupService, {
      getSetup: () => create(GetSetupResponseSchema, { setup }),
      getInstallation: () => ({
        profile: setup.profile,
        setupFinished: true,
        features: ["support", "customers", "multi_server"],
      }),
      saveSetup: (req) => {
        onSave(req);
        return { setup };
      },
    });
  });
}

describe("SettingsView", () => {
  it("shows the profile and its features, without business details", async () => {
    renderWithApi(<SettingsView canManage={false} />, api(finished));
    expect(await screen.findByText("Personal shared")).toBeInTheDocument();
    expect(await screen.findByText("Support desk: on")).toBeInTheDocument();
    expect(screen.getByText("Storefront, checkout and invoices: off")).toBeInTheDocument();
    expect(screen.getByText("host1.example.com")).toBeInTheDocument();
    expect(screen.queryByRole("heading", { name: "Business" })).toBeNull();
    // Readers cannot change anything.
    expect(screen.queryByRole("button", { name: /^Change/ })).toBeNull();
    expect(screen.queryByRole("heading", { name: "Email health" })).toBeNull();
  });

  it("changes where backups go and how long they are kept", async () => {
    const onSave = vi.fn();
    const refuse = vi
      .fn()
      .mockReturnValueOnce("Backups: this place cannot be used: no such bucket");
    renderWithApi(
      <SettingsView canManage />,
      createRouterTransport(({ service }) => {
        service(SetupService, {
          getSetup: () => create(GetSetupResponseSchema, { setup: finished }),
          getInstallation: () => ({ profile: finished.profile, setupFinished: true, features: [] }),
          saveSetup: (req) => {
            onSave(req);
            const why = refuse();
            if (why) throw new ConnectError(why, Code.InvalidArgument);
            return { setup: finished };
          },
        });
        service(BackupService, {
          getBackupPlace: () => ({ place: { name: "/srv/backups", sameDisk: true } }),
        });
      }),
    );
    // What the server found stays in view.
    expect(await screen.findByText(/on the same disk as the projects/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Change Backups" }));
    expect(screen.queryByRole("radio", { name: /over SSH/ })).toBeNull();
    fireEvent.click(screen.getByRole("radio", { name: /No backups for now/ }));
    expect(screen.queryByLabelText("Every backup, days")).toBeNull();
    fireEvent.click(screen.getByRole("radio", { name: "A directory on this server" }));
    fireEvent.change(screen.getByLabelText("Directory"), { target: { value: "/srv/backups" } });
    expect(screen.getByLabelText("Every backup, days")).toHaveValue(7);
    fireEvent.change(screen.getByLabelText("Then one a month, months"), {
      target: { value: "12" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText(/no such bucket/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText("Saved.")).toBeInTheDocument();
    const req = onSave.mock.calls[1]?.[0] as SaveSetupRequest;
    expect(req.answers?.backups).toMatchObject({
      target: BackupTarget.LOCAL,
      localPath: "/srv/backups",
      keep: { days: 7, weeks: 4, months: 12 },
    });
  });

  it("saves a changed section", async () => {
    const onSave = vi.fn();
    renderWithApi(<SettingsView canManage />, api(finished, onSave));
    fireEvent.click(await screen.findByRole("button", { name: "Change AI" }));
    fireEvent.change(screen.getByLabelText("AI provider"), {
      target: { value: String(AiProvider.ANTHROPIC) },
    });
    fireEvent.change(screen.getByLabelText("API key"), { target: { value: "sk-2" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(onSave).toHaveBeenCalledTimes(1));
    const req = onSave.mock.calls[0]?.[0] as SaveSetupRequest;
    expect(req.answers?.ai?.provider).toBe(AiProvider.ANTHROPIC);
    expect(req.secrets?.aiKey).toBe("sk-2");
    // Settings saves a section without marking a wizard step, and without answers that nobody gave.
    expect(req.step).toBe(SetupStep.UNSPECIFIED);
    expect(req.answers?.roles).toEqual([]);
    expect(await screen.findByText("Saved.")).toBeInTheDocument();
  });

  it("adds a relay for emails, and sends a test email", async () => {
    const onSave = vi.fn();
    const answers = [
      () =>
        new ConnectError("smtp.example.com refused the address: 550 no", Code.FailedPrecondition),
      () => ({ address: "olive@example.org" }),
    ];
    let setup = finished;
    const { container } = renderWithApi(
      <SettingsView canManage />,
      createRouterTransport(({ service }) => {
        service(SetupService, {
          getSetup: () => create(GetSetupResponseSchema, { setup }),
          getInstallation: () => ({ profile: finished.profile, setupFinished: true, features: [] }),
          saveSetup: (req) => {
            onSave(req);
            setup = create(SetupSchema, {
              profile: finished.profile,
              finishedAt: finished.finishedAt,
              answers: req.answers,
              secrets: { smtpPassword: true },
              emailStatus: {
                problem: "Nothing listens at smtp.example.com:587.",
                failedAt: timestampFromDate(new Date("2026-12-23T08:00:00Z")),
              },
            });
            return { setup };
          },
          sendTestEmail: () => {
            const a = answers.shift()?.();
            if (a instanceof ConnectError) throw a;
            return a ?? {};
          },
        });
      }),
    );
    expect(await screen.findByText(/^Nobody is written to/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Send a test email" })).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Change Email" }));
    fireEvent.change(screen.getByLabelText("Relay"), { target: { value: "smtp.example.com" } });
    fireEvent.change(screen.getByLabelText("Port"), { target: { value: "2525" } });
    fireEvent.change(screen.getByLabelText("Emails are from"), {
      target: { value: "panel@example.com" },
    });
    expect(screen.queryByLabelText("Password")).toBeNull();
    fireEvent.change(screen.getByLabelText("User name"), { target: { value: "panel" } });
    fireEvent.change(screen.getByLabelText("Password"), { target: { value: "s3cret" } });
    expect(screen.queryByLabelText("What SPF needs")).toBeNull();
    fireEvent.click(screen.getByLabelText("The projects' mail goes through it, too"));
    fireEvent.change(screen.getByLabelText("What SPF needs"), {
      target: { value: "include:relay.example.com" },
    });
    await expectAccessible(container);
    fireEvent.click(screen.getByRole("button", { name: "Save" }));

    // The password is stored, not shown.
    expect(await screen.findByText("smtp.example.com, port 2525")).toBeInTheDocument();
    const req = onSave.mock.calls[0]?.[0] as SaveSetupRequest;
    expect(req.answers?.email).toMatchObject({
      host: "smtp.example.com",
      port: 2525,
      sender: "panel@example.com",
      user: "panel",
      projects: true,
      spf: "include:relay.example.com",
    });
    expect(screen.getByText("Goes through it, too")).toBeInTheDocument();
    expect(req.secrets?.smtpPassword).toBe("s3cret");
    expect(screen.getByText("Stored")).toBeInTheDocument();
    expect(container).not.toHaveTextContent("s3cret");
    expect(screen.getByText(/Nothing listens at smtp.example.com:587/)).toBeInTheDocument();

    const button = screen.getByRole("button", { name: "Send a test email" });
    fireEvent.click(button);
    expect(await screen.findByText(/refused the address: 550 no/)).toBeInTheDocument();
    await waitFor(() => expect(button).toBeEnabled());
    fireEvent.click(button);
    expect(
      await screen.findByText(/The relay took an email to olive@example.org/),
    ).toBeInTheDocument();
  });

  it("points managers to the wizard while setup is not finished", async () => {
    renderWithApi(<SettingsView canManage />, api(create(SetupSchema)));
    expect(await screen.findByRole("link", { name: "Continue setup" })).toBeInTheDocument();
  });
});
