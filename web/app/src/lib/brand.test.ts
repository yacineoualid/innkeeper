// SPDX-License-Identifier: AGPL-3.0-only

import { readdirSync, readFileSync, statSync } from "node:fs";
import { join } from "node:path";
import { create } from "@bufbuild/protobuf";
import { FaceSchema, PictureSchema } from "@innkeeper/api";
import { beforeEach, describe, expect, it } from "vitest";
import { hasLook, iconOf, isOurs, parseFace, readFace, wear, writeFace } from "./brand.ts";

const blue = create(FaceSchema, {
  name: "Bärs & Co",
  color: "#0B5FFF",
  stylesheet: "/brand/color/0B5FFF.css",
});

describe("a brand's look", () => {
  beforeEach(() => {
    document.head.innerHTML = '<title>x</title><link rel="icon" href="/favicon.svg">';
    delete document.documentElement.dataset.brand;
  });

  it("is in the page, as innkeeper-core writes it", () => {
    expect(readFace()).toBeUndefined();
    const meta = document.createElement("meta");
    meta.name = "ik-brand";
    // With what a later version may say.
    meta.content = '{"name":"<b>Bärs</b>","color":"","saysInnkeeper":true,"later":1}';
    document.head.append(meta);
    expect(readFace()).toMatchObject({ name: "<b>Bärs</b>", saysInnkeeper: true });
    meta.content = "no JSON";
    expect(readFace()).toBeUndefined();
    expect(parseFace(writeFace(blue))).toEqual(blue);
    expect(hasLook(create(FaceSchema, { saysInnkeeper: true }))).toBe(false);
    expect(hasLook(blue)).toBe(true);
  });

  it("is put on and taken off", () => {
    const sheet = () => document.getElementById("ik-brand-colors")?.getAttribute("href");
    const icons = () =>
      [...document.querySelectorAll('link[rel="icon"]')].map((l) => l.getAttribute("href"));
    wear(blue);
    expect(document.title).toBe("Bärs & Co");
    expect(document.documentElement.dataset.brand).toBe("");
    expect(sheet()).toBe("/brand/color/0B5FFF.css");
    expect(icons()).toEqual(["/brand/letter/0B5FFF/B.svg"]);
    const kept = document.getElementById("ik-brand-colors");
    wear(blue);
    expect(document.getElementById("ik-brand-colors")).toBe(kept);
    wear(create(FaceSchema, { ...blue, stylesheet: "/brand/color/AA0000.css" }));
    expect(sheet()).toBe("/brand/color/AA0000.css");
    expect(document.querySelectorAll("#ik-brand-colors")).toHaveLength(1);
    wear(undefined);
    expect(document.title).toBe("Innkeeper");
    expect(document.documentElement.dataset.brand).toBeUndefined();
    expect(sheet()).toBeUndefined();
    expect(icons()).toEqual(["/favicon.svg"]);
  });

  it("has a letter where there is no icon", () => {
    expect(iconOf(create(FaceSchema, { name: "ähre" }))).toBe("/brand/letter/76232F/%C3%84.svg");
    expect(iconOf(create(FaceSchema, {}))).toBe("/favicon.svg");
    const icon = create(PictureSchema, { url: "/brand/picture/1.png", width: 512, height: 512 });
    expect(iconOf(create(FaceSchema, { name: "x", icon }))).toBe("/brand/picture/1.png");
  });

  it("is not that of the console", () => {
    expect(["/console", "/console/brands", "/setup"].map(isOurs)).toEqual([true, true, true]);
    expect(["/panel", "/consoles", "/", "/sign-in"].map(isOurs)).toEqual(Array(4).fill(false));
  });
});

/**
 * What customers read does not name the program that their host runs (ADR-0067, decision 16). The
 * console does, and so may the pages that only the staff see.
 */
describe("our name", () => {
  const forCustomers = [
    "components/panel",
    "components/people",
    "components/account",
    "shop",
    "pay",
  ];
  const files = (dir: string): string[] =>
    readdirSync(dir).flatMap((f) => {
      const path = join(dir, f);
      if (statSync(path).isDirectory()) return files(path);
      return /\.tsx?$/.test(f) && !f.includes(".test.") ? [path] : [];
    });
  it.each(forCustomers)("is in no sentence of %s", (dir) => {
    const all = files(join(import.meta.dirname, "..", dir));
    expect(all.length).toBeGreaterThan(1);
    for (const path of all) {
      const code = readFileSync(path, "utf8")
        .replace(/\/\*[\s\S]*?\*\//g, "")
        .replace(/(^|\s)\/\/.*$/gm, "")
        .replace(/saysInnkeeper/g, "");
      expect(code.match(/.*\bInnkeeper\b.*/g) ?? [], path).toEqual([]);
    }
  });
});
