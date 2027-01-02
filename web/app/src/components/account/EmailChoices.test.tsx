// SPDX-License-Identifier: AGPL-3.0-only

import { createRouterTransport } from "@connectrpc/connect";
import { NoticeKind, NoticeService } from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { EmailChoices } from "./EmailChoices.tsx";

function show(emails: boolean, calls: unknown[] = []) {
  let backups = true;
  return renderWithApi(
    <EmailChoices />,
    createRouterTransport(({ service }) => {
      service(NoticeService, {
        listNoticeChoices: () => ({
          emails,
          places: [
            { choices: [{ kind: NoticeKind.SERVERS, wanted: true }] },
            {
              customerId: "c1",
              customerName: "Annas Bakery",
              choices: [
                { kind: NoticeKind.SITES, wanted: true },
                { kind: NoticeKind.BACKUPS, wanted: backups },
              ],
            },
          ],
        }),
        setNoticeChoice: (req) => {
          calls.push({ at: req.customerId, kind: req.kind, wanted: req.wanted });
          backups = req.wanted;
          return {};
        },
      });
    }),
  );
}

describe("EmailChoices", () => {
  it("shows what one gets in each place, and turns one off", async () => {
    const calls: unknown[] = [];
    show(true, calls);
    const annas = await screen.findByRole("group", { name: "About the projects of Annas Bakery" });
    expect(within(annas).getAllByRole("switch")).toHaveLength(2);
    const backups = within(annas).getByRole("switch", { name: "A backup that failed" });
    expect(backups).toBeChecked();
    await expectAccessible();
    fireEvent.click(backups);
    await waitFor(() => expect(backups).not.toBeChecked());
    expect(calls).toEqual([{ at: "c1", kind: NoticeKind.BACKUPS, wanted: false }]);
    expect(
      screen.getByRole("group", { name: "About your servers and your own projects" }),
    ).toBeInTheDocument();
  });

  it("shows nothing where no emails can be sent", async () => {
    const { container } = show(false);
    await waitFor(() => expect(container.querySelector("switch")).toBeNull());
    expect(screen.queryByText("What we write to you about")).not.toBeInTheDocument();
  });
});
