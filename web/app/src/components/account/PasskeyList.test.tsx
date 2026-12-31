// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { createRouterTransport } from "@connectrpc/connect";
import {
  AccountService,
  BeginAddPasskeyResponseSchema,
  DeletePasskeyResponseSchema,
  FinishAddPasskeyResponseSchema,
  ListPasskeysResponseSchema,
  type Passkey,
  PasskeySchema,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { StepUpProvider } from "../StepUp.tsx";
import { fakePasskeys, fakeRegistration, renderWithApi } from "../test-utils.tsx";
import { PasskeyList } from "./PasskeyList.tsx";

const created = timestampFromDate(new Date("2026-12-01T10:00:00Z"));

function server(initial: Passkey[], calls: { remove?: string[]; added?: string[] } = {}) {
  let passkeys = initial;
  return createRouterTransport(({ service }) => {
    service(AccountService, {
      listPasskeys: () => create(ListPasskeysResponseSchema, { passkeys }),
      deletePasskey: (req) => {
        calls.remove?.push(req.id);
        passkeys = passkeys.filter((p) => p.id !== req.id);
        return create(DeletePasskeyResponseSchema, {});
      },
      beginAddPasskey: () =>
        create(BeginAddPasskeyResponseSchema, {
          ceremonyId: "a1",
          creationOptionsJson: JSON.stringify({
            challenge: "AQID",
            rp: { id: "panel.example.com", name: "Innkeeper" },
            user: { id: "BAU", name: "ada@example.com", displayName: "Ada" },
            pubKeyCredParams: [{ type: "public-key", alg: -7 }],
          }),
        }),
      finishAddPasskey: (req) => {
        calls.added?.push(req.name);
        const p = create(PasskeySchema, { id: "new", name: req.name, createdAt: created });
        passkeys = [...passkeys, p];
        return create(FinishAddPasskeyResponseSchema, { passkey: p });
      },
    });
  });
}

const key = (id: string, name: string) => create(PasskeySchema, { id, name, createdAt: created });

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("PasskeyList", () => {
  it("removes a passkey after a confirmation", async () => {
    fakePasskeys();
    const calls = { remove: [] as string[] };
    renderWithApi(
      <StepUpProvider>
        <PasskeyList />
      </StepUpProvider>,
      server([key("k1", "Laptop"), key("k2", "")], calls),
    );

    expect(await screen.findByText("Laptop")).toBeInTheDocument();
    expect(screen.getByText("Unnamed passkey")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Remove Laptop" }));
    fireEvent.click(screen.getByRole("button", { name: "Remove passkey" }));
    await waitFor(() => expect(screen.queryByText("Laptop")).not.toBeInTheDocument());
    expect(calls.remove).toEqual(["k1"]);
  });

  it("does not offer to remove the only passkey", async () => {
    fakePasskeys();
    renderWithApi(
      <StepUpProvider>
        <PasskeyList />
      </StepUpProvider>,
      server([key("k1", "Laptop")]),
    );
    expect(await screen.findByRole("button", { name: "Remove Laptop" })).toBeDisabled();
  });

  it("adds a named passkey", async () => {
    const credentials = fakePasskeys();
    credentials.create.mockResolvedValue(fakeRegistration());
    const calls = { added: [] as string[] };
    renderWithApi(
      <StepUpProvider>
        <PasskeyList />
      </StepUpProvider>,
      server([key("k1", "Laptop")], calls),
    );

    fireEvent.click(await screen.findByRole("button", { name: "Add a passkey" }));
    const called = screen.getByLabelText("What do you call it?");
    expect(called).toHaveFocus();
    fireEvent.change(called, { target: { value: "Phone" } });
    fireEvent.click(screen.getByRole("button", { name: "Add it" }));
    expect(await screen.findByText("Phone")).toBeInTheDocument();
    expect(calls.added).toEqual(["Phone"]);
    expect(credentials.create).toHaveBeenCalledOnce();
  });
});
