// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { timestampFromMs } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import { ListPeopleResponseSchema, PeopleService, PersonInvitationSchema } from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { StepUpProvider } from "../StepUp.tsx";
import { renderWithApi } from "../test-utils.tsx";
import { People } from "./People.tsx";

const roles = [
  { id: "owner", name: "Owner", description: "Says who else may." },
  { id: "member", name: "Member", description: "Sees and changes all." },
  { id: "read_only", name: "Read-only", description: "Sees all." },
];

function server(over: {
  emails?: boolean;
  /** Whether Mia has shown that her address is hers. */
  confirmed?: boolean;
  invitations?: object[];
  calls?: unknown[];
  url?: string;
}) {
  const { emails = false, confirmed = true, invitations = [], calls = [], url = "" } = over;
  return createRouterTransport(({ service }) => {
    service(PeopleService, {
      listPeople: () =>
        create(ListPeopleResponseSchema, {
          roles,
          emails,
          emailRecovery: true,
          customerName: "Annas Bakery",
          people: [
            {
              user: { id: "u1", name: "Anna", email: "anna@example.com" },
              role: "owner",
              emailConfirmed: true,
            },
            {
              user: { id: "u2", name: "Mia", email: "mia@example.com" },
              emailConfirmed: confirmed,
              role: "member",
              sshKeys: [
                { id: "k1", name: "laptop", project: "shop" },
                { id: "k2", name: "deploy", project: "blog" },
              ],
            },
          ],
          invitations: invitations.map((i) => create(PersonInvitationSchema, i)),
        }),
      invitePerson: (req) => {
        calls.push({ email: req.email, role: req.role, at: req.customerId || req.projectId });
        if (req.email === "anna@example.com")
          throw new ConnectError("anna@example.com is here already", Code.AlreadyExists);
        return { invitation: { id: "i1", email: req.email, role: req.role }, url };
      },
      cancelInvitation: (req) => {
        calls.push({ cancel: req.id });
        return {};
      },
      changeRole: (req) => {
        calls.push({ user: req.userId, role: req.role, at: req.customerId || req.projectId });
        return {};
      },
      sendRecovery: (req) => {
        calls.push({ link: req.userId });
        if (req.userId !== "u2")
          throw new ConnectError("only your host can", Code.PermissionDenied);
        return {};
      },
      setEmailRecovery: (req) => {
        calls.push({ emailRecovery: req.on, at: req.customerId });
        return {};
      },
      removePerson: (req) => {
        calls.push({ remove: req.userId, keys: req.sshKeyIds });
        return {};
      },
    });
  });
}

function show(over: Parameters<typeof server>[0], canManage = true) {
  renderWithApi(
    <StepUpProvider>
      <People
        place={{ customerId: "c1" }}
        title="People"
        intro="They sign in."
        nobody="Nobody yet."
        canManage={canManage}
        myId="u1"
      />
    </StepUpProvider>,
    server(over),
  );
}

describe("People", () => {
  it("changes another person's role, and not one's own", async () => {
    const calls: unknown[] = [];
    show({ calls });
    fireEvent.change(await screen.findByLabelText("Role of Mia"), { target: { value: "owner" } });
    await waitFor(() => expect(calls).toEqual([{ user: "u2", role: "owner", at: "c1" }]));
    expect(screen.queryByLabelText("Role of Anna")).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Remove Anna" })).not.toBeInTheDocument();
  });

  it("removes somebody with the keys that are ticked", async () => {
    const calls: unknown[] = [];
    show({ calls });
    fireEvent.click(await screen.findByRole("button", { name: "Remove Mia" }));
    expect(screen.getByText(/change the passwords of databases/)).toBeInTheDocument();
    expect(screen.getByLabelText("laptop, in shop")).toBeChecked();
    fireEvent.click(screen.getByLabelText("deploy, in blog"));
    fireEvent.click(screen.getByRole("button", { name: "Remove Mia" }));
    await waitFor(() => expect(calls).toEqual([{ remove: "u2", keys: ["k1"] }]));
  });

  it("invites by email, or shows the link where there is no relay", async () => {
    const calls: unknown[] = [];
    show({ calls, url: "https://panel.example.com/invite#token=abc" });
    const invite = async (email: string) => {
      fireEvent.change(await screen.findByLabelText("Email address"), { target: { value: email } });
      fireEvent.click(screen.getByRole("button", { name: "Invite" }));
    };
    await invite("anna@example.com");
    expect(await screen.findByText(/is here already/)).toBeInTheDocument();
    await invite("gus@example.com");
    expect(await screen.findByLabelText("Invitation link")).toHaveValue(
      "https://panel.example.com/invite#token=abc",
    );
    expect(calls.at(-1)).toEqual({ email: "gus@example.com", role: "member", at: "c1" });
  });

  it("says what became of an invitation's email", async () => {
    const calls: unknown[] = [];
    const at = timestampFromMs(Date.UTC(2026, 11, 25, 12));
    show({
      calls,
      emails: true,
      invitations: [
        { id: "i1", email: "a@example.com", role: "member", inviter: "Anna", emailedAt: at },
        { id: "i2", email: "b@example.com", role: "owner", emailProblem: "Unknown address." },
        { id: "i3", email: "c@example.com", role: "member" },
      ],
    });
    const list = await screen.findByRole("list", { name: "Invitations" });
    const [sent, failed, waiting] = within(list).getAllByRole("listitem");
    expect(sent).toHaveTextContent(/Invited by Anna.*Emailed/);
    expect(failed).toHaveTextContent(/could not be sent. Unknown address./);
    expect(waiting).toHaveTextContent(/The email is on its way/);
    fireEvent.click(
      screen.getByRole("button", { name: "Cancel the invitation for b@example.com" }),
    );
    await waitFor(() => expect(calls).toEqual([{ cancel: "i2" }]));
  });

  it("sends somebody a way back in, and lets a customer turn that off for its people", async () => {
    const calls: unknown[] = [];
    show({ calls, emails: true });
    fireEvent.click(await screen.findByRole("button", { name: "Lost passkeys? Send Mia a link" }));
    expect(await screen.findByText(/An email goes to/)).toHaveTextContent("mia@example.com");
    fireEvent.click(screen.getByRole("switch", { name: /gets back in by a link/ }));
    await waitFor(() =>
      expect(calls).toEqual([{ link: "u2" }, { emailRecovery: false, at: "c1" }]),
    );
  });

  it("sends no link to an address that is nobody's yet", async () => {
    show({ emails: true, confirmed: false });
    expect(await screen.findByText(/mia@example.com .* Address not confirmed yet/)).toBeVisible();
    expect(screen.queryByRole("button", { name: /Send Mia a link/ })).toBeNull();
  });

  it("offers no links where no emails can be sent", async () => {
    show({});
    expect(await screen.findByText("Mia")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Lost passkeys/ })).not.toBeInTheDocument();
    expect(screen.queryByRole("switch")).not.toBeInTheDocument();
  });

  it("shows those who do not manage people only who is there", async () => {
    show({ calls: [] }, false);
    expect(await screen.findByText("Mia")).toBeInTheDocument();
    expect(screen.getByText("Member")).toBeInTheDocument();
    expect(screen.queryByRole("button")).not.toBeInTheDocument();
  });
});
