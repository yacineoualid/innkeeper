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
  sendFile,
  UploadCancelled,
  type UploadClient,
  uploadChunkBytes,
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

describe("sendFile", () => {
  function fakeClient(doneAt?: number) {
    const calls = {
      start: [] as unknown[],
      chunks: [] as { offset: bigint; size: number }[],
      cancels: 0,
    };
    let received = 0n;
    const client: UploadClient = {
      async startUpload(req) {
        calls.start.push(req);
        return { uploadId: "u1", done: req.size === 0n };
      },
      async sendUploadChunk(req) {
        calls.chunks.push({ offset: req.offset, size: req.data.length });
        received += BigInt(req.data.length);
        return { received, done: doneAt === undefined ? false : Number(received) >= doneAt };
      },
      async cancelUpload() {
        calls.cancels++;
      },
    };
    return { client, calls };
  }
  const target = { projectId: "a1", path: "sites/blog/public/photo.jpg", replace: false };

  it("sends a file in order, a mebibyte at a time", async () => {
    const size = 2.5 * uploadChunkBytes;
    const { client, calls } = fakeClient(size);
    const progress: number[] = [];
    await sendFile(
      client,
      target,
      new Blob([new Uint8Array(size)]),
      (n) => progress.push(n),
      new AbortController().signal,
    );
    expect(calls.start).toEqual([{ ...target, size: BigInt(size) }]);
    expect(calls.chunks).toEqual([
      { offset: 0n, size: uploadChunkBytes },
      { offset: BigInt(uploadChunkBytes), size: uploadChunkBytes },
      { offset: BigInt(2 * uploadChunkBytes), size: uploadChunkBytes / 2 },
    ]);
    expect(progress.at(-1)).toBe(size);
    expect(calls.cancels).toBe(0);
  });

  it("needs no chunk for an empty file", async () => {
    const { client, calls } = fakeClient();
    await sendFile(client, target, new Blob([]), () => {}, new AbortController().signal);
    expect(calls.chunks).toHaveLength(0);
  });

  it("cancels on the server when stopped or refused", async () => {
    const stop = new AbortController();
    const { client, calls } = fakeClient();
    const progress = (n: number) => {
      if (n >= uploadChunkBytes) stop.abort();
    };
    await expect(
      sendFile(
        client,
        target,
        new Blob([new Uint8Array(3 * uploadChunkBytes)]),
        progress,
        stop.signal,
      ),
    ).rejects.toBeInstanceOf(UploadCancelled);
    expect(calls.chunks).toHaveLength(1);
    expect(calls.cancels).toBe(1);

    const refused = fakeClient();
    refused.client.sendUploadChunk = async () => {
      throw new Error("no space left on device");
    };
    await expect(
      sendFile(refused.client, target, new Blob(["abc"]), () => {}, new AbortController().signal),
    ).rejects.toThrow("no space");
    expect(refused.calls.cancels).toBe(1);

    // A server that never says the file is whole.
    const silent = fakeClient();
    await expect(
      sendFile(silent.client, target, new Blob(["abc"]), () => {}, new AbortController().signal),
    ).rejects.toThrow("did not confirm");
  });
});
