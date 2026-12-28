// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import {
  GetMoveResponseSchema,
  MoveDatabaseReportSchema,
  MoveLineSchema,
  MovePart,
  MoveSchema,
  MoveState,
  MoveWord,
} from "@innkeeper/api";
import { describe, expect, it } from "vitest";
import { atWords, byPart, databaseTrouble, reportText } from "./moves.ts";

const line = (part: MovePart, name: string, word: MoveWord, text = "") =>
  create(MoveLineSchema, { part, name, word, text });

describe("moves", () => {
  it("groups the lines by what they are about", () => {
    const groups = byPart([
      line(MovePart.ACCOUNT, "anna", MoveWord.COMES),
      line(MovePart.SITES, "example.com", MoveWord.COMES),
      line(MovePart.SITES, "example.net", MoveWord.DECIDE),
    ]);
    expect(groups.map((g) => [g.part, g.lines.length])).toEqual([
      ["The account", 1],
      ["Sites and domains", 2],
    ]);
  });

  it("says what the server is at", () => {
    const at = (state: MoveState, at: string, bytesRead = 0n, bytes = 0n) =>
      atWords(create(MoveSchema, { state, at, bytesRead, bytes }));
    expect(at(MoveState.LOOKING, "", 1n << 20n, 1n << 30n)).toBe(
      "The server reads the archive. 1.0 MiB of 1.0 GiB of the archive are read.",
    );
    expect(at(MoveState.MOVING, "waiting")).toMatch(/waits for the server/);
    expect(at(MoveState.MOVING, "")).toBe("The server begins.");
    expect(at(MoveState.MOVING, "anna_shop", 1n << 20n)).toBe(
      "The server loads the database anna_shop. 1.0 MiB are read.",
    );
  });

  it("says what is wrong with a database, and nothing of a whole one", () => {
    const of = (init: object) => databaseTrouble(create(MoveDatabaseReportSchema, init));
    expect(of({ expectedTables: 3, tables: 3 })).toBe("");
    expect(
      of({ expectedTables: 3, tables: 1, failed: 1, errors: ["Unknown engine"], cut: true }),
    ).toBe(
      "The end of its dump is missing in the archive. It has 1 table here, and 3 in the archive. 1 statement failed: Unknown engine.",
    );
  });

  it("writes a report to keep", () => {
    const text = reportText(
      create(GetMoveResponseSchema, {
        move: {
          accountName: "anna",
          domain: "example.com",
          archive: "cpmove-anna.tar.gz",
          projectName: "anna",
          state: MoveState.MOVED,
        },
        lines: [line(MovePart.MAIL, "mailboxes", MoveWord.STAYS, "2 mailboxes.")],
        report: {
          files: 1200n,
          folders: 1n,
          bytes: 2048n,
          rewritten: 1,
          databases: [{ name: "anna_shop", tables: 4, expectedTables: 4 }],
          users: [
            { name: "anna_shop", found: true },
            { name: "anna_old", files: ["public_html/old.php"] },
          ],
          mailboxes: [
            { address: "info@example.com", messages: 1n, bytes: 512n },
            { address: "old@example.com", problem: "It is not on this server." },
          ],
          certificates: [{ domain: "example.net", problem: "Its chain is broken." }],
          leftOut: [{ reason: "It is cPanel's own.", count: 2n, examples: ["logs"] }],
        },
      }),
    );
    expect(text).toBe(`The account anna (example.com), from cpmove-anna.tar.gz
Project here: anna. Here, not live.

WHAT CAME OF IT
1,200 files in 1 folder came along, 2.0 KiB in all.
1 .htaccess file has the home's new path.
Database anna_shop: 4 tables, all of it.
Database user anna_shop: it has its old password.
Database user anna_old: it has a new password. These files name it: public_html/old.php
Mailbox info@example.com: 1 message, 512 B.
Mailbox old@example.com: It is not on this server.
Certificate of example.net: Its chain is broken.
Left out, 2 files: It is cPanel's own. logs

MAIL
Stays behind: mailboxes. 2 mailboxes.
`);
  });
});
