// SPDX-License-Identifier: AGPL-3.0-only

import { describe, expect, it } from "vitest";
import { guessColumns, linesOf, listedSize, readTable } from "./mailboxList.ts";

const all = { domain: "example.com", host: "", hourly: true };

describe("readTable", () => {
  it("reads what people and spreadsheets write", () => {
    expect(readTable("anna@example.com\nbert@example.com\n").rows).toEqual([
      ["anna@example.com"],
      ["bert@example.com"],
    ]);
    expect(readTable("a@x.example;5;p,w\r\n\r\nb@x.example;;").rows).toEqual([
      ["a@x.example", "5", "p,w"],
      ["b@x.example", "", ""],
    ]);
    expect(readTable('\uFEFFa@x.example,"say ""hi"", you",x\nb@x.example\n').rows).toEqual([
      ["a@x.example", 'say "hi", you', "x"],
      ["b@x.example", "", ""],
    ]);
    expect(readTable('a@x.example\t" two\nlines "\t z ').rows).toEqual([
      ["a@x.example", " two\nlines ", "z"],
    ]);
    expect(readTable("  \n").rows).toEqual([]);
  });
  it("knows a line with names of columns", () => {
    const t = readTable("Email,Password,Quota\nanna@example.com,secret,250");
    expect(t.head).toEqual(["Email", "Password", "Quota"]);
    expect(guessColumns(t)).toEqual(["address", "password", "sizeInMB"]);
    expect(
      guessColumns(
        readTable("Mailbox;Size (GB);Password;Old server;Old user name;Old password;Note\na;;;;;;"),
      ),
    ).toEqual(["address", "size", "password", "host", "oldUser", "oldPassword", "nothing"]);
    // A name twice counts once, and a list of names only is no list with names of columns.
    expect(guessColumns(readTable("Email;Backup email\na;b"))).toEqual(["address", "nothing"]);
    expect(readTable("anna\nbert").head).toBeUndefined();
  });
});

describe("guessColumns", () => {
  it("goes by what is in them", () => {
    const of = (s: string) => guessColumns(readTable(s));
    expect(of("anna@x.example;250;secret\nbert@x.example;500;hidden")).toEqual([
      "address",
      "sizeInMB",
      "password",
    ]);
    expect(of("anna;5;first;mail.old.example;a@old.example;second;")).toEqual([
      "address",
      "size",
      "password",
      "host",
      "oldUser",
      "oldPassword",
      "nothing",
    ]);
  });
});

describe("listedSize", () => {
  it("takes units, and none", () => {
    expect(listedSize("2", "g")).toBe(2n << 30n);
    expect(listedSize("0,5", "g")).toBe(1n << 29n);
    expect(listedSize("250", "m")).toBe(250n << 20n);
    expect(listedSize("3 GiB", "m")).toBe(3n << 30n);
    expect(listedSize("Unlimited", "m")).toBe(0n);
    expect(listedSize("", "g")).toBe(0n);
    expect(listedSize("much", "g")).toBeUndefined();
  });
});

describe("linesOf", () => {
  it("fills in what the list leaves out", () => {
    const t = readTable("anna;first\nbert@example.org;second\n;third");
    const { lines, problems } = linesOf(t, ["address", "password"], {
      ...all,
      host: " mail.old.example ",
    });
    expect(lines[0]).toEqual({
      address: "anna@example.com",
      sizeBytes: 0n,
      password: "first",
      fetchHost: "mail.old.example",
      fetchUsername: "",
      fetchPassword: "first",
      fetchHourly: true,
    });
    expect(lines[1]?.address).toBe("bert@example.org");
    expect([...problems]).toEqual([[2, "It has no address."]]);
  });
  it("keeps the two passwords apart", () => {
    const t = readTable(
      "a@x.example;new;old;mail.a.example\nb@x.example;new;;mail.b.example\nc@x.example;;x;",
    );
    const { lines, problems } = linesOf(t, ["address", "password", "oldPassword", "host"], all);
    expect(lines.map((l) => [l.password, l.fetchPassword, l.fetchHost, l.fetchHourly])).toEqual([
      ["new", "old", "mail.a.example", true],
      ["new", "", "mail.b.example", true],
      ["", "", "", false],
    ]);
    expect([...problems]).toEqual([[1, "It has no password for mail.b.example."]]);
  });
  it("says what is no size", () => {
    const { problems } = linesOf(readTable("a@x.example;big"), ["address", "size"], all);
    expect([...problems]).toEqual([[0, "Its size is not a number."]]);
  });
});
