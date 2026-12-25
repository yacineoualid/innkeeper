// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError } from "@connectrpc/connect";
import {
  ReadWordPressJobResponseSchema,
  WordPressJobKind,
  WordPressJobSchema,
  WordPressJobState,
  WordPressSchema,
} from "@innkeeper/api";
import { describe, expect, it } from "vitest";
import {
  canUndo,
  describeJob,
  isBusy,
  isNews,
  signInAddress,
  updateRequest,
  wordPressUpdates,
} from "./wordpress.ts";

const wp = create(WordPressSchema, {
  version: "7.1",
  newVersion: "7.2",
  translations: true,
  plugins: [
    { name: "akismet", title: "Akismet", version: "1", newVersion: "2", active: true },
    { name: "hello", title: "Hello", version: "1", active: true },
    { name: "old", title: "Old", version: "3", newVersion: "4" },
  ],
  themes: [{ name: "twenty", title: "Twenty", version: "1.0", newVersion: "1.1", active: true }],
});

const ticket = "t".repeat(43);

describe("WordPress", () => {
  it("lists the updates there are, and asks for those that were chosen", () => {
    const updates = wordPressUpdates(wp);
    expect(updates.map((u) => [u.label, u.versions])).toEqual([
      ["WordPress", "7.1 to 7.2"],
      ["Akismet (plugin)", "1 to 2"],
      ["Old (plugin, not in use)", "3 to 4"],
      ["Twenty (theme)", "1.0 to 1.1"],
      ["Translations", undefined],
    ]);
    expect(updateRequest(updates)).toEqual({
      core: true,
      translations: true,
      plugins: ["akismet", "old"],
      themes: ["twenty"],
    });
    expect(updateRequest(updates.slice(1, 2))).toEqual({
      core: false,
      translations: false,
      plugins: ["akismet"],
      themes: [],
    });
    expect(wordPressUpdates(create(WordPressSchema, { version: "7.2" }))).toEqual([]);
  });

  it("says what a change did", () => {
    const job = (kind: WordPressJobKind, state: WordPressJobState, message = "") =>
      describeJob(create(WordPressJobSchema, { kind, state, message }));
    const { UPDATE, MOVE, UNDO } = WordPressJobKind;
    const { RUNNING, SUCCEEDED, FAILED, PUT_BACK } = WordPressJobState;
    expect(job(UPDATE, RUNNING)).toMatchObject({ tone: "info", title: "Updating" });
    expect(job(UPDATE, SUCCEEDED)).toMatchObject({ tone: "success", title: "Done" });
    expect(job(MOVE, SUCCEEDED).text).toBe("WordPress lives at the site's address now.");
    expect(job(UNDO, SUCCEEDED, "The site answered 500.")).toEqual({
      tone: "warning",
      title: "The undoing is done",
      text: "The site answered 500.",
    });
    expect(job(UPDATE, PUT_BACK, "The site answered 500.")).toEqual({
      tone: "warning",
      title: "The update broke the site, so it is back as it was",
      text: "The site answered 500.",
    });
    expect(job(MOVE, FAILED)).toEqual({
      tone: "danger",
      title: "The move failed",
      text: "The server gave no details.",
    });
  });

  it("offers to undo what is not undone yet", () => {
    const copyMadeAt = timestampFromDate(new Date());
    const res = (kind: WordPressJobKind, state: WordPressJobState, copy = true) =>
      canUndo(
        create(ReadWordPressJobResponseSchema, {
          job: { kind, state },
          copyMadeAt: copy ? copyMadeAt : undefined,
        }),
      );
    const { UPDATE, UNDO } = WordPressJobKind;
    const { RUNNING, SUCCEEDED, FAILED, PUT_BACK } = WordPressJobState;
    expect(res(UPDATE, SUCCEEDED)).toBe(true);
    expect(res(UPDATE, FAILED)).toBe(true);
    expect(res(UNDO, FAILED)).toBe(true);
    expect(res(UPDATE, SUCCEEDED, false)).toBe(false);
    expect(res(UPDATE, RUNNING)).toBe(false);
    expect(res(UPDATE, PUT_BACK)).toBe(false);
    expect(res(UNDO, SUCCEEDED)).toBe(false);
    expect(canUndo(undefined)).toBe(false);
  });

  it("tells of what a change said for a day", () => {
    const ended = new Date("2026-12-22T12:00:00Z");
    const job = create(WordPressJobSchema, { message: "x", endedAt: timestampFromDate(ended) });
    expect(isNews(job, ended.getTime() + 60_000)).toBe(true);
    expect(isNews(job, ended.getTime() + 25 * 60 * 60_000)).toBe(false);
    expect(isNews(create(WordPressJobSchema, { endedAt: job.endedAt }), ended.getTime())).toBe(
      false,
    );
  });

  it("keeps a ticket and a site's key out of what browsers send", () => {
    const url = "https://example.com/.innkeeper/login";
    expect(signInAddress({ url, ticket, openUrl: "", openKey: "" })).toBe(`${url}#${ticket}`);
    // As the edge's page for closed sites reads it.
    const closed = new URL(
      signInAddress({
        url,
        ticket,
        openUrl: "https://example.com/.innkeeper/open",
        openKey: "k+/=",
      }),
    );
    expect(closed.origin + closed.pathname + closed.search).toBe(
      "https://example.com/.innkeeper/open",
    );
    const params = new URLSearchParams(closed.hash.slice(1));
    expect(params.get("key")).toBe("k+/=");
    expect(params.get("to")).toBe(`/.innkeeper/login#${ticket}`);
  });

  it("knows a server that is busy", () => {
    expect(isBusy(new ConnectError("wait", Code.ResourceExhausted))).toBe(true);
    expect(isBusy(new ConnectError("no", Code.NotFound))).toBe(false);
    expect(isBusy(new Error("no"))).toBe(false);
  });
});
