// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { createRouterTransport } from "@connectrpc/connect";
import {
  AuditEventSchema,
  AuditService,
  ListEventsResponseSchema,
  VerifyLogResponseSchema,
} from "@innkeeper/api";
import { fireEvent, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { renderWithApi } from "../test-utils.tsx";
import { AuditLog } from "./AuditLog.tsx";

const event = (id: bigint, action: string, actorName = "") =>
  create(AuditEventSchema, { id, action, actorName, details: { method: "passkey" } });

function server(intact: boolean) {
  return createRouterTransport(({ service }) => {
    service(AuditService, {
      listEvents: (req) =>
        req.beforeId === 0n
          ? create(ListEventsResponseSchema, {
              events: [event(3n, "auth.sign_in", "Ada"), event(2n, "auth.sign_out", "Ada")],
              nextBeforeId: 2n,
            })
          : create(ListEventsResponseSchema, { events: [event(1n, "setup.token_issued")] }),
      verifyLog: () =>
        create(
          VerifyLogResponseSchema,
          intact
            ? { intact: true, eventsChecked: 3n }
            : {
                intact: false,
                eventsChecked: 1n,
                firstBrokenId: 2n,
                reason: "its content does not match its hash",
              },
        ),
    });
  });
}

describe("AuditLog", () => {
  it("lists events newest first and loads older ones", async () => {
    renderWithApi(<AuditLog />, server(true));
    expect(await screen.findByText("Signed in")).toBeInTheDocument();
    expect(screen.getByText("Signed out")).toBeInTheDocument();
    expect(screen.queryByText("Setup link created")).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Show older ones" }));
    expect(await screen.findByText("Setup link created")).toBeInTheDocument();
    expect(screen.getByText("System")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Show older ones" })).not.toBeInTheDocument();
  });

  it("reports the integrity check", async () => {
    renderWithApi(<AuditLog />, server(false));
    fireEvent.click(await screen.findByRole("button", { name: "Check the log" }));
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "The log is broken at entry 2: its content does not match its hash. The 1 before it are as they were written.",
    );
  });
});
