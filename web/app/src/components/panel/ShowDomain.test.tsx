// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import { DomainProofSchema, SiteService } from "@innkeeper/api";
import { fireEvent, screen, waitFor } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { expectAccessible, renderWithApi, signedIn } from "../test-utils.tsx";
import { ShowDomain } from "./ShowDomain.tsx";

const proof = create(DomainProofSchema, {
  domain: "left.example",
  recordName: "_innkeeper.left.example",
  recordValue: "aword",
  lookedAt: timestampFromDate(new Date("2026-12-27T10:00:00Z")),
});

function show(permissions: string[], canManage = true) {
  const calls: unknown[] = [];
  let there = false;
  const onChange = vi.fn(async () => {});
  const view = renderWithApi(
    <ShowDomain
      proof={proof}
      projectId="p1"
      what="The site is not there"
      canManage={canManage}
      onChange={onChange}
    />,
    createRouterTransport(({ service }) => {
      signedIn(service, { role: permissions.length > 0 ? "admin" : "", permissions });
      service(SiteService, {
        lookAtDomain: (req) => {
          calls.push({ look: req.domain, in: req.projectId });
          if (calls.length > 2) throw new ConnectError("nobody answers", Code.Unavailable);
          const proven = there;
          there = true;
          return { proven };
        },
        confirmDomain: (req) => {
          calls.push({ confirm: req.domain });
          return {};
        },
      });
    }),
  );
  return { ...view, calls, onChange };
}

describe("ShowDomain", () => {
  it("has the record to copy, and looks for it", async () => {
    const { calls, container, onChange } = show([]);
    expect(await screen.findByText("Show that left.example is yours")).toBeVisible();
    expect(screen.getByLabelText("Name of the TXT record")).toHaveValue("_innkeeper.left.example");
    expect(screen.getByLabelText("Value of the TXT record")).toHaveValue("aword");
    expect(screen.queryByRole("button", { name: "I know that it is theirs" })).toBeNull();
    await expectAccessible(container);
    const look = screen.getByRole("button", { name: "Look now for the record of left.example" });
    fireEvent.click(look);
    expect(await screen.findByText(/The record is not there yet/)).toBeVisible();
    await waitFor(() => expect(look).toBeEnabled());
    fireEvent.click(look);
    await waitFor(() => expect(onChange).toHaveBeenCalledTimes(2));
    expect(screen.queryByText(/The record is not there yet/)).toBeNull();
    fireEvent.click(look);
    expect(await screen.findByText(/obody answers/)).toBeVisible();
    expect(calls[0]).toEqual({ look: "left.example", in: "p1" });
  });

  it("lets the staff say that it is theirs", async () => {
    const { calls, onChange } = show(["projects.manage"]);
    fireEvent.click(await screen.findByRole("button", { name: "I know that it is theirs" }));
    await waitFor(() => expect(onChange).toHaveBeenCalled());
    expect(calls).toEqual([{ confirm: "left.example" }]);
  });

  it("has no buttons for those who may change nothing", async () => {
    show([], false);
    expect(await screen.findByText("Show that left.example is yours")).toBeVisible();
    expect(screen.queryByRole("button", { name: /Look now/ })).toBeNull();
  });
});
