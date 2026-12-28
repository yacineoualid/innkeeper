// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromMs } from "@bufbuild/protobuf/wkt";
import { createRouterTransport } from "@connectrpc/connect";
import {
  ReadSupportNumbersResponseSchema,
  type SupportMonthSchema,
  SupportNumbersService,
} from "@innkeeper/api";
import { fireEvent, screen, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { supportTable } from "../../lib/numbers.ts";
import * as saving from "../../lib/saveFile.ts";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { SupportNumbers } from "./SupportNumbers.tsx";

type Month = MessageInitShape<typeof SupportMonthSchema>;

const january = {
  month: timestampFromMs(Date.UTC(2027, 0, 1)),
  asked: 10,
  byEmail: 4,
  trouble: 3,
  billing: 6,
  other: 1,
  written: 2,
  answered: 8,
  waiting: 2,
  halfAnswered: 1200,
  mostAnswered: 18_000,
  halfDone: 200_000,
  helped: 3,
  notHelped: 1,
  draftsAsTheyWere: 1,
  draftsChangedALittle: 2,
  draftsNotUsed: 1,
} satisfies Month;
const december = { month: timestampFromMs(Date.UTC(2026, 11, 1)) } satisfies Month;

const show = (months: Month[], year: Month) =>
  renderWithApi(
    <SupportNumbers />,
    createRouterTransport(({ service }) =>
      service(SupportNumbersService, {
        readSupportNumbers: () => create(ReadSupportNumbersResponseSchema, { months, year }),
      }),
    ),
  );

const rowsOf = (name: string) =>
  within(screen.getByRole("table", { name }))
    .getAllByRole("row")
    .map((r) => [...r.querySelectorAll("th, td")].map((c) => c.textContent).join(" | "));

afterEach(() => vi.restoreAllMocks());

describe("the numbers of the support", () => {
  it("say how many ask, and how soon they are answered", async () => {
    const { container } = show([december, january], january);
    expect((await screen.findByText("Half have an answer within")).nextSibling).toHaveTextContent(
      "20 minutes",
    );
    expect(screen.getByText("Wait for a first answer").nextSibling).toHaveTextContent("2");
    expect(screen.getByText("Said that it helped").nextSibling).toHaveTextContent("75% of 4");
    const slider = screen.getByRole("slider", { name: /^New tickets/ });
    fireEvent.focus(slider);
    expect(slider).toHaveAttribute("aria-valuetext", "January 2027: 10");
    expect(rowsOf("Each month").slice(1)).toEqual([
      "January 2027 | 10 | 4 | 3 | 6 | 1 | 20 minutes | 5 hours | 2 days | 3 of 4 | 2",
      "December 2026 | – | – | – | – | – | – | – | – | – | –",
    ]);
    expect(rowsOf("Drafts of the model").slice(1)).toEqual([
      "Sent as it was | 1 | 25%",
      "Changed a little | 2 | 50%",
      "Changed a lot | 0 | 0%",
      "Not used | 1 | 25%",
    ]);
    await expectAccessible(container);
  });

  it("can be saved as a table", async () => {
    const save = vi.spyOn(saving, "saveFile").mockImplementation(() => {});
    show([december, january], january);
    fireEvent.click(await screen.findByRole("button", { name: "Save as a table" }));
    const [name, type, content] = save.mock.calls[0] ?? [];
    expect([name, type]).toEqual(["support.csv", "text/csv"]);
    const lines = new TextDecoder().decode((content as Uint8Array[])[0]).split("\r\n");
    expect(lines.map((l) => l.slice(0, 7))).toEqual(["month,a", "2026-12", "2027-01", ""]);
    const months = create(ReadSupportNumbersResponseSchema, { months: [january] }).months;
    const [heads, row] = supportTable(months);
    expect(heads?.[9]).toBe("half_answered_seconds");
    expect(row).toEqual(
      ["2027-01", 10, 4, 3, 6, 1, 2, 8, 2, 1200, 18_000, 200_000, 3, 1, 1, 2, 0, 1].map(String),
    );
  });

  it("have no drafts without a model, and nothing without tickets", async () => {
    const { unmount } = show([january], { ...january, ...none, helped: 0, notHelped: 0 });
    expect(await screen.findByText("New tickets")).toBeVisible();
    expect(screen.queryByRole("table", { name: "Drafts of the model" })).toBeNull();
    expect(screen.getByText("Said that it helped").nextSibling).toHaveTextContent(/^–$/);
    unmount();
    show([december], december);
    expect(await screen.findByText(/^Nobody has asked anything/)).toBeVisible();
  });
});

const none = { draftsAsTheyWere: 0, draftsChangedALittle: 0, draftsNotUsed: 0 };
