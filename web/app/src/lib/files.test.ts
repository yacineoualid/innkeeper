// SPDX-License-Identifier: AGPL-3.0-only

import { describe, expect, it } from "vitest";
import {
  baseName,
  breadcrumbs,
  checkFileName,
  checkFilePath,
  cleanPath,
  decodeText,
  encodeText,
  joinPath,
  languageFor,
  modeOctal,
  modeString,
  parentPath,
  parseMode,
  relativeTo,
} from "./files.ts";

describe("paths", () => {
  it("joins and splits paths from the home", () => {
    expect(joinPath("", "sites")).toBe("sites");
    expect(joinPath("sites", "blog")).toBe("sites/blog");
    expect(parentPath("sites/blog/public")).toBe("sites/blog");
    expect(parentPath("sites")).toBe("");
    expect(baseName("sites/blog/index.php")).toBe("index.php");
    expect(baseName("index.php")).toBe("index.php");
    expect(cleanPath("./sites//blog/")).toBe("sites/blog");
  });

  it("makes breadcrumbs from the home", () => {
    expect(breadcrumbs("")).toEqual([{ label: "Home", path: "" }]);
    expect(breadcrumbs("sites/blog")).toEqual([
      { label: "Home", path: "" },
      { label: "sites", path: "sites" },
      { label: "blog", path: "sites/blog" },
    ]);
  });

  it("finds a path in the home", () => {
    expect(relativeTo("/home/alice", "/home/alice/sites/blog/public")).toBe("sites/blog/public");
    expect(relativeTo("/home/alice", "/home/alice")).toBe("");
    expect(relativeTo("/home/alice", "/home/alicex/sites")).toBeUndefined();
  });

  it("checks names and paths", () => {
    expect(checkFileName("index.php")).toBeUndefined();
    expect(checkFileName(".htaccess")).toBeUndefined();
    for (const bad of ["", "a/b", ".", "..", "a\0b", "é".repeat(128)]) {
      expect(checkFileName(bad), bad).toBeDefined();
    }
    expect(checkFilePath("sites/blog/index.php")).toBeUndefined();
    expect(checkFilePath("a..b")).toBeUndefined();
    for (const bad of [
      "",
      " ",
      "/etc/passwd",
      "sites/../../bob",
      "..",
      "a\0b",
      "a/".repeat(2049),
    ]) {
      expect(checkFilePath(bad), bad).toBeDefined();
    }
  });
});

describe("modes", () => {
  it("writes and reads permission bits", () => {
    expect(modeString(0o755)).toBe("rwxr-xr-x");
    expect(modeString(0o640)).toBe("rw-r-----");
    expect(modeOctal(0o644)).toBe("644");
    expect(modeOctal(0o7)).toBe("007");
    expect(parseMode("644")).toBe(0o644);
    expect(parseMode(" 0755 ")).toBe(0o755);
    for (const bad of ["", "64", "888", "4755", "rwx", "1777"]) {
      expect(parseMode(bad), bad).toBeUndefined();
    }
  });
});

describe("text", () => {
  it("decodes UTF-8 text and keeps its line endings and byte order mark", () => {
    expect(decodeText(encodeText("<?php\necho 'é';\n"))).toEqual({
      text: "<?php\necho 'é';\n",
      lineSeparator: "\n",
    });
    expect(decodeText(encodeText("a\r\nb\r\n"))?.lineSeparator).toBe("\r\n");
    expect(decodeText(encodeText("a\r\nb\nc"))?.lineSeparator).toBe("\n");
    const bom = new Uint8Array([0xef, 0xbb, 0xbf, 0x61]);
    const t = decodeText(bom);
    expect(t?.text).toBe("\uFEFFa");
    expect(Array.from(encodeText(t?.text ?? ""))).toEqual(Array.from(bom));
  });

  it("refuses what is not text", () => {
    expect(decodeText(new Uint8Array([0x89, 0x50, 0x4e, 0x47]))).toBeUndefined();
    expect(decodeText(new Uint8Array([0x61, 0x00, 0x62]))).toBeUndefined();
  });

  it("finds a file's language from its name", () => {
    expect(languageFor("index.php")).toBe("php");
    expect(languageFor("style.CSS")).toBe("css");
    expect(languageFor("docker-compose.yml")).toBe("yaml");
    expect(languageFor(".htaccess")).toBeUndefined();
    expect(languageFor("README")).toBeUndefined();
  });
});
