// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { PersonRoleSchema } from "@innkeeper/api";
import { expect, it } from "vitest";
import { dayIn } from "./format.ts";
import { askedWhen, guestIn, guestMayDo, hereWhen, mayDo } from "./people.ts";

const now = new Date("2026-12-31T09:00:00");
const at = (day: string) => timestampFromDate(new Date(`${day}T22:00:00`));
const role = (id: string) =>
  create(PersonRoleSchema, { id, name: "Editor", description: "Edits." });

it("says when somebody was here last, and when they were asked in", () => {
  expect(hereWhen(undefined, now)).toBe("Not here yet");
  expect(hereWhen(timestampFromDate(new Date("2026-12-31T00:01:00")), now)).toBe("Here today");
  // Less than a day ago, and yesterday all the same.
  expect(hereWhen(at("2026-12-30"), now)).toBe("Here yesterday");
  expect(hereWhen(at("2026-12-12"), now)).toBe(
    `Here on ${dayIn(new Date("2026-12-12T12:00"), now)}`,
  );
  expect(askedWhen(at("2026-12-30"), now)).toBe("yesterday");
  expect(askedWhen(undefined, now)).toBe("");
});

it("has the year only for days that are far away, in another one", () => {
  expect(dayIn(new Date("2026-02-02T12:00"), now)).not.toContain("2026");
  expect(dayIn(new Date("2027-01-05T12:00"), now)).not.toContain("2027");
  expect(dayIn(new Date("2027-09-05T12:00"), now)).toContain("2027");
  expect(dayIn(new Date("2025-05-02T12:00"), now)).toContain("2025");
});

it("says a role that it does not know in the words of the server", () => {
  expect(mayDo(role("member")).label).toBe("Everything, but not the bills");
  expect(mayDo(role("editor"))).toEqual({ label: "Editor", hint: "Edits." });
  expect(guestMayDo(role("editor"))).toEqual({ label: "Editor", hint: "Edits." });
  expect(guestIn(role("member"), "shop")).toBe("Only the project shop");
  expect(guestIn(role("read_only"), "shop")).toBe("Only look at shop");
  expect(guestIn(role("editor"), "shop")).toBe("Editor, only in shop");
});
