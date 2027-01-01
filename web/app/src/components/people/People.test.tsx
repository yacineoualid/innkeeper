// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { timestampFromMs } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  ListPeopleResponseSchema,
  PeopleService,
  PersonInvitationSchema,
  ProjectGuestsSchema,
} from "@innkeeper/api";
import { cleanup, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { StepUpProvider } from "../StepUp.tsx";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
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
  guests?: object[];
  calls?: unknown[];
  url?: string;
}) {
  const {
    emails = false,
    confirmed = true,
    invitations = [],
    guests = [],
    calls = [],
    url = "",
  } = over;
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
          guests: guests.map((g) => create(ProjectGuestsSchema, g)),
          guestRoles: roles.slice(1),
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
        if (req.role === "owner") throw new ConnectError("ask your host", Code.FailedPrecondition);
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

const shop = { id: "p1", name: "shop" };

function show(
  over: Parameters<typeof server>[0],
  { canManage = true, projects = [shop] }: { canManage?: boolean; projects?: (typeof shop)[] } = {},
) {
  return renderWithApi(
    <StepUpProvider>
      <People
        place={{ customerId: "c1" }}
        head={(action) => (
          <>
            <h1>People</h1>
            {action}
          </>
        )}
        projects={projects}
        nobody="Nobody yet."
        canManage={canManage}
        myId="u1"
      />
    </StepUpProvider>,
    server(over),
  );
}

/** Opens somebody at the side. */
async function open(name: string) {
  fireEvent.click(await screen.findByRole("button", { name: `Change ${name}` }));
  return within(await screen.findByRole("dialog"));
}

const rows = async (label = "People") =>
  within(await screen.findByRole("list", { name: label })).getAllByRole("listitem");

const inDays = (n: number) => timestampFromMs(Date.now() + n * 86_400_000);

describe("People", () => {
  it("says in plain words who gets in, and what they may do", async () => {
    const { container } = show({
      guests: [
        {
          projectId: "p1",
          project: "shop",
          people: [
            {
              user: { id: "u3", name: "Gus", email: "gus@example.com" },
              role: "read_only",
              emailConfirmed: true,
            },
          ],
          invitations: [
            { id: "i9", email: "new@example.com", role: "member", createdAt: inDays(0) },
          ],
        },
      ],
      invitations: [
        { id: "i8", email: "lea@example.com", role: "read_only", expiresAt: inDays(6) },
      ],
    });
    expect((await rows()).map((li) => li.textContent)).toEqual([
      "AAnnaanna@example.comEverything, and the bills That is youYour account",
      "MMiamia@example.comEverything, but not the bills Not here yetChange",
      "GGusgus@example.comOnly look at shop A guest. Not here yetChange",
      expect.stringMatching(/^Llea@example\.com.*Only look The link works until .*Take back$/),
      "Nnew@example.comInvited todayOnly the project shop Take back",
    ]);
    expect(screen.getByRole("link", { name: "Your account" })).toHaveAttribute(
      "href",
      "/panel/account",
    );
    await expectAccessible(container);
  });

  it("changes what another person may do, and not one's own", async () => {
    const calls: unknown[] = [];
    show({ calls });
    const mia = await open("Mia");
    expect(mia.getByRole("button", { name: "Save" })).toBeDisabled();
    fireEvent.click(mia.getByRole("radio", { name: "Only look" }));
    fireEvent.click(mia.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(calls).toEqual([{ user: "u2", role: "read_only", at: "c1" }]));
    await waitFor(() => expect(mia.getByRole("button", { name: "Save" })).toBeEnabled());
    fireEvent.click(mia.getByRole("radio", { name: "Everything, and the bills" }));
    fireEvent.click(mia.getByRole("button", { name: "Save" }));
    expect(await mia.findByText(/^Ask your host/)).toBeVisible();
    expect(screen.queryByRole("button", { name: "Change Anna", hidden: true })).toBeNull();
  });

  it("changes a guest in their project", async () => {
    const calls: unknown[] = [];
    show({
      calls,
      guests: [
        {
          projectId: "p1",
          project: "shop",
          people: [{ user: { id: "u2", name: "Mia", email: "mia@example.com" }, role: "member" }],
        },
      ],
    });
    const mia = await open("Mia in shop");
    // Nobody is an owner of one project.
    expect(mia.getAllByRole("radio")).toHaveLength(2);
    expect(mia.getByRole("radio", { name: "Work in it" })).toBeChecked();
    fireEvent.click(mia.getByRole("radio", { name: "Only look" }));
    fireEvent.click(mia.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(calls).toEqual([{ user: "u2", role: "read_only", at: "p1" }]));
  });

  it("removes somebody with the keys that are ticked", async () => {
    const calls: unknown[] = [];
    show({ calls });
    const mia = await open("Mia");
    fireEvent.click(mia.getByRole("button", { name: /^Take all of it back/ }));
    expect(mia.getByText(/change the passwords of databases/)).toBeInTheDocument();
    expect(mia.getByLabelText("laptop, in shop")).toBeChecked();
    fireEvent.click(mia.getByLabelText("deploy, in blog"));
    fireEvent.click(mia.getByRole("button", { name: "Remove Mia" }));
    await waitFor(() => expect(calls).toEqual([{ remove: "u2", keys: ["k1"] }]));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("lets somebody in by email, or shows the link where there is no relay", async () => {
    const calls: unknown[] = [];
    show({ calls, url: "https://panel.example.com/invite#token=abc" });
    fireEvent.click(await screen.findByRole("button", { name: "Let somebody in" }));
    const window = within(await screen.findByRole("dialog", { name: "Let somebody in" }));
    const invite = (email: string) => {
      fireEvent.change(window.getByLabelText("Their email address"), { target: { value: email } });
      fireEvent.click(window.getByRole("button", { name: "Make the link" }));
    };
    expect(window.getByRole("radio", { name: "Everything, but not the bills" })).toBeChecked();
    invite("anna@example.com");
    expect(await window.findByText(/is here already/)).toBeVisible();
    expect(window.getByLabelText("Their email address")).toHaveFocus();
    invite("gus@example.com");
    expect(await window.findByLabelText("Invitation link")).toHaveValue(
      "https://panel.example.com/invite#token=abc",
    );
    expect(calls.at(-1)).toEqual({ email: "gus@example.com", role: "member", at: "c1" });
    fireEvent.click(window.getByRole("button", { name: "Done" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("lets a guest into one project", async () => {
    const calls: unknown[] = [];
    show({ calls, emails: true }, { projects: [shop, { id: "p2", name: "blog" }] });
    fireEvent.click(await screen.findByRole("button", { name: "Let somebody in" }));
    const window = within(await screen.findByRole("dialog"));
    expect(window.queryByLabelText("Which project")).toBeNull();
    fireEvent.click(window.getByRole("radio", { name: "One project, and nothing else" }));
    fireEvent.change(window.getByLabelText("Which project"), { target: { value: "p2" } });
    fireEvent.click(window.getByRole("checkbox", { name: /^They only look/ }));
    fireEvent.change(window.getByLabelText("Their email address"), {
      target: { value: "gus@example.com" },
    });
    fireEvent.click(window.getByRole("button", { name: "Send the link" }));
    expect(await window.findByText(/An email with a link goes to/)).toBeVisible();
    expect(calls).toEqual([{ email: "gus@example.com", role: "read_only", at: "p2" }]);
  });

  it("names the only project, and offers none where there is none", async () => {
    show({});
    fireEvent.click(await screen.findByRole("button", { name: "Let somebody in" }));
    expect(
      await screen.findByRole("radio", { name: "The project shop, and nothing else" }),
    ).toBeVisible();
    cleanup();
    show({}, { projects: [] });
    fireEvent.click(await screen.findByRole("button", { name: "Let somebody in" }));
    expect(await screen.findAllByRole("radio")).toHaveLength(3);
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
    const [sent, failed, waiting] = (await rows()).slice(2);
    expect(sent).toHaveTextContent(/Invited .*by Anna\. The email is sent/);
    expect(failed).toHaveTextContent(/could not be sent\. Unknown address\./);
    expect(waiting).toHaveTextContent(/The email is on its way/);
    fireEvent.click(
      screen.getByRole("button", { name: "Take back the invitation for b@example.com" }),
    );
    await waitFor(() => expect(calls).toEqual([{ cancel: "i2" }]));
  });

  it("sends somebody a way back in, and lets a customer turn that off for its people", async () => {
    const calls: unknown[] = [];
    show({ calls, emails: true });
    fireEvent.click(await screen.findByRole("switch", { name: /get back in by a link/ }));
    await waitFor(() => expect(calls).toEqual([{ emailRecovery: false, at: "c1" }]));
    const mia = await open("Mia");
    fireEvent.click(mia.getByRole("button", { name: /^They have lost their passkeys/ }));
    fireEvent.click(mia.getByRole("button", { name: "Send Mia a link" }));
    expect(await mia.findByText(/An email goes to/)).toHaveTextContent("mia@example.com");
    expect(calls.at(-1)).toEqual({ link: "u2" });
  });

  it("sends no link to an address that is nobody's yet", async () => {
    show({ emails: true, confirmed: false });
    expect(await screen.findByText(/mia@example.com .* Address not confirmed yet/)).toBeVisible();
    const mia = await open("Mia");
    expect(mia.queryByRole("button", { name: /lost their passkeys/ })).toBeNull();
  });

  it("offers no links where no emails can be sent", async () => {
    show({});
    const mia = await open("Mia");
    expect(mia.queryByRole("button", { name: /lost their passkeys/ })).toBeNull();
    expect(screen.queryByRole("switch", { hidden: true })).toBeNull();
  });

  it("shows those who do not manage people only who is there", async () => {
    show({ calls: [], emails: true }, { canManage: false });
    expect(await screen.findByText("Mia")).toBeInTheDocument();
    expect(screen.getByText("Everything, but not the bills")).toBeInTheDocument();
    expect(screen.queryByRole("button")).not.toBeInTheDocument();
    expect(screen.queryByRole("switch")).not.toBeInTheDocument();
  });
});
