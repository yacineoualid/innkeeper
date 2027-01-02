// SPDX-License-Identifier: AGPL-3.0-only

import type { MessageInitShape } from "@bufbuild/protobuf";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  type DeleteAccountRequest,
  InTheWayKind,
  LeavingService,
  type ReadLeavingResponseSchema,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { StepUpProvider } from "../StepUp.tsx";
import { expectAccessible, renderWithApi, signedIn } from "../test-utils.tsx";
import { YourData } from "./Leaving.tsx";

function render(
  page: React.ReactElement,
  leaving: MessageInitShape<typeof ReadLeavingResponseSchema> = {},
  fails = false,
) {
  const deleted: DeleteAccountRequest[] = [];
  const transport = createRouterTransport(({ service }) => {
    signedIn(service, { user: { email: "anna@example.org", name: "Anna" } });
    service(LeavingService, {
      readMyData: () => ({ file: '{"kept_about_you": {}}' }),
      readLeaving: () => leaving,
      deleteAccount: (req) => {
        deleted.push(req);
        if (fails) throw new ConnectError("something stands in the way", Code.FailedPrecondition);
        return {};
      },
    });
  });
  renderWithApi(<StepUpProvider>{page}</StepUpProvider>, transport);
  return deleted;
}

describe("what is kept about somebody", () => {
  it("gives somebody a file with what is kept about them", async () => {
    const made = vi.fn((_: Blob) => "blob:x");
    vi.stubGlobal("URL", Object.assign(URL, { createObjectURL: made, revokeObjectURL: vi.fn() }));
    render(<YourData />);
    fireEvent.click(await screen.findByRole("button", { name: "Download my data" }));
    await waitFor(() => expect(made).toHaveBeenCalledOnce());
    expect(await made.mock.calls[0]?.[0].text()).toBe('{"kept_about_you": {}}');
  });
});

describe("the end of an account", () => {
  it("says what has to be done first, with a way to each", async () => {
    render(<YourData />, {
      inTheWay: [
        { kind: InTheWayKind.HOST },
        {
          kind: InTheWayKind.PRODUCTS,
          customerId: "c1",
          customerName: "Tulips",
          names: ["Small hosting"],
        },
        { kind: InTheWayKind.PROJECTS, customerId: "c1", customerName: "Tulips", names: ["shop"] },
        { kind: InTheWayKind.ORDERS, customerId: "c1", customerName: "Tulips", names: ["A-1"] },
        { kind: InTheWayKind.BILLS, customerId: "c1", customerName: "Tulips" },
        { kind: InTheWayKind.CUSTOMERS, customerId: "c2", customerName: "Agency" },
      ],
    });
    const list = within(await screen.findByRole("list", { name: "What to do first" }));
    await expectAccessible();
    expect(list.getAllByRole("listitem")).toHaveLength(6);
    for (const [name, href] of [
      ["Staff and roles", "/console/staff"],
      ["What you have", "/panel/products"],
      ["remove them", "/panel"],
      ["Bills", "/panel/bills"],
    ] as const) {
      expect(list.getByRole("link", { name })).toHaveAttribute("href", href);
    }
    expect(screen.queryByRole("button", { name: /Delete my account/ })).toBeNull();
  });

  it("deletes it once one has typed one's address, and says what ends with it", async () => {
    const deleted = render(<YourData />, {
      closes: [{ id: "c1", name: "Tulips", others: 1 }],
      staff: true,
      sshKeys: ["laptop in team"],
    });
    fireEvent.click(await screen.findByRole("button", { name: "Delete my account…" }));
    const form = within(screen.getByRole("form", { name: "Delete your account" }));
    await expectAccessible();
    expect(form.getByText(/You are the last owner of Tulips/)).toHaveTextContent(
      "One other person loses what they have there.",
    );
    expect(form.getByText("You leave the staff.")).toBeVisible();
    fireEvent.click(form.getByRole("button", { name: "Delete my account" }));
    expect(await form.findByText("Enter anna@example.org.")).toBeVisible();
    expect(deleted).toHaveLength(0);
    fireEvent.click(form.getByRole("checkbox", { name: /laptop in team/ }));
    fireEvent.change(form.getByLabelText("Your email address, to confirm"), {
      target: { value: " Anna@example.org " },
    });
    fireEvent.click(form.getByRole("button", { name: "Delete my account" }));
    expect(await screen.findByText("Your account is deleted")).toBeVisible();
    expect(deleted[0]).toMatchObject({ keepSshKeys: true });
    expect(screen.getByRole("link", { name: "Go to the sign-in page" })).toBeVisible();
  });

  it("says why it did not work", async () => {
    render(<YourData />, {}, true);
    fireEvent.click(await screen.findByRole("button", { name: "Delete my account…" }));
    expect(screen.queryByRole("checkbox")).toBeNull();
    fireEvent.change(await screen.findByLabelText("Your email address, to confirm"), {
      target: { value: "anna@example.org" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Delete my account" }));
    expect(await screen.findByText(/something stands in the way/i)).toBeVisible();
    expect(screen.queryByText("Your account is deleted")).toBeNull();
  });
});
