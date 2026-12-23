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
import { renderWithApi } from "../test-utils.tsx";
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
    renderWithApi(<SettingsView canManage={false} email="" />, api(finished));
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
      <SettingsView canManage email="" />,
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
    fireEvent.click(screen.getByRole("radio", { name: /Another server, over SSH/ }));
    expect(screen.getByText(/nothing is backed up. Choose a directory/)).toBeInTheDocument();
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
    renderWithApi(<SettingsView canManage email="" />, api(finished, onSave));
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
    // Settings saves a section without marking a wizard step.
    expect(req.step).toBe(SetupStep.UNSPECIFIED);
    expect(await screen.findByText("Saved.")).toBeInTheDocument();
  });

  it("points managers to the wizard while setup is not finished", async () => {
    renderWithApi(<SettingsView canManage email="" />, api(create(SetupSchema)));
    expect(await screen.findByRole("link", { name: "Continue setup" })).toBeInTheDocument();
  });
});
