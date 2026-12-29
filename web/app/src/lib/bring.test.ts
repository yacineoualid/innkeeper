// SPDX-License-Identifier: AGPL-3.0-only

import { Code, ConnectError, createClient } from "@connectrpc/connect";
import { BringService, BringState, createTransport, DomainPlace } from "@innkeeper/api";
import { describe, expect, it, vi } from "vitest";
import { bringWords, checkArchive, placeWords, sendArchive } from "./bring.ts";
import { UploadCancelled } from "./files.ts";

const MiB = 1 << 20;

/** A server that takes parts in their order, and what it was asked for. */
function server(have = 0) {
  const s = {
    have,
    offsets: [] as number[],
    beginning: "",
    // What goes wrong at some calls, by their number.
    wrong: new Map<number, "away" | "lost" | "refused">(),
    calls: 0,
  };
  return {
    s,
    client: {
      beginUpload: async (r: { beginning: Uint8Array }) => {
        s.beginning = Array.from(r.beginning.slice(0, 4), (b) =>
          b.toString(16).padStart(2, "0"),
        ).join("");
        return { have: BigInt(s.have), uploadId: "u1" };
      },
      uploadPart: async (r: { uploadId: string; offset: bigint; data: Uint8Array }) => {
        expect(r.uploadId).toBe("u1");
        const wrong = s.wrong.get(++s.calls);
        if (wrong === "refused") throw new ConnectError("no", Code.FailedPrecondition);
        if (wrong === "away") throw new ConnectError("away", Code.Unavailable);
        s.offsets.push(Number(r.offset));
        if (Number(r.offset) === s.have) s.have += r.data.length;
        // The part came, and the answer did not.
        if (wrong === "lost") throw ConnectError.from(new TypeError("Failed to fetch"));
        return { have: BigInt(s.have) };
      },
    },
  };
}

const file = (size: number) => new File([new Uint8Array(size)], "backup-anna.tar.gz");

describe("sendArchive", () => {
  const noWait = async () => {};

  it("sends a file in parts, and goes on where the server is", async () => {
    const { s, client } = server(MiB);
    const seen: number[] = [];
    await sendArchive(
      client,
      "p1",
      file(2.5 * MiB),
      (n) => seen.push(n),
      new AbortController().signal,
      noWait,
    );
    expect(s.offsets).toEqual([MiB, 2 * MiB]);
    expect(seen).toEqual([MiB, 2 * MiB, 2.5 * MiB]);
    // SHA-256 of a MiB of zeros.
    expect(s.beginning).toBe("30e14955");
  });

  it("knows a connection that broke by what the client itself makes of it", async () => {
    let calls = 0;
    vi.stubGlobal("fetch", async (input: RequestInfo | URL) => {
      if (++calls % 2 === 1) throw new TypeError("Failed to fetch");
      const begins = String(input instanceof Request ? input.url : input).endsWith("BeginUpload");
      return Response.json(begins ? { uploadId: "u1" } : { have: String(MiB) });
    });
    const client = createClient(BringService, createTransport("https://panel.example/rpc"));
    const away: boolean[] = [];
    await sendArchive(
      client,
      "p1",
      file(MiB),
      (_, a) => away.push(a),
      new AbortController().signal,
      noWait,
    );
    vi.unstubAllGlobals();
    expect(away).toEqual([true, false, true, false]);
  });

  it("stops at once while it waits for a connection", async () => {
    const { s, client } = server();
    s.wrong.set(1, "away");
    const stop = new AbortController();
    const sent = sendArchive(
      client,
      "p1",
      file(MiB),
      (_, away) => away && setTimeout(() => stop.abort()),
      stop.signal,
      () => new Promise(() => {}),
    );
    await expect(sent).rejects.toThrow(UploadCancelled);
    expect(s.calls).toBe(1);
  });

  it("waits for a connection that is away, and for an answer that was lost", async () => {
    const { s, client } = server();
    s.wrong.set(1, "away").set(2, "away").set(4, "lost");
    const waited: number[] = [];
    const away: boolean[] = [];
    await sendArchive(
      client,
      "p1",
      file(3 * MiB),
      (_, a) => away.push(a),
      new AbortController().signal,
      async (n) => waited.push(n),
    );
    expect(waited).toEqual([1, 2, 1]);
    expect(away.filter(Boolean)).toHaveLength(3);
    expect(s.have).toBe(3 * MiB);
  });

  it("ends with what is refused, and when somebody stops it", async () => {
    const { s, client } = server();
    s.wrong.set(1, "refused");
    const signal = new AbortController();
    await expect(
      sendArchive(client, "p1", file(MiB), () => {}, signal.signal, noWait),
    ).rejects.toThrow("no");
    const progress = vi.fn((n: number) => {
      if (n >= MiB) signal.abort();
    });
    await expect(
      sendArchive(client, "p1", file(3 * MiB), progress, signal.signal, noWait),
    ).rejects.toThrow(UploadCancelled);
    expect(s.have).toBe(MiB);
  });

  it("ends if the server never takes a part", async () => {
    const { client } = server();
    client.uploadPart = async () => ({ have: 0n });
    await expect(
      sendArchive(client, "p1", file(MiB), () => {}, new AbortController().signal, noWait),
    ).rejects.toThrow("does not take the file");
  });
});

it("says what is wrong with a file before it is sent", () => {
  const most = 5n << 30n;
  expect(checkArchive({ name: "backup-1.tar.gz", size: 10 }, most)).toBe("");
  expect(checkArchive({ name: "Backup.TGZ", size: 10 }, most)).toBe("");
  expect(checkArchive({ name: "site.zip", size: 10 }, most)).toMatch(/not a full backup/);
  expect(checkArchive({ name: "backup-1.tar.gz", size: 0 }, most)).toMatch(/empty/);
  expect(checkArchive({ name: "backup-1.tar.gz", size: 6 * 2 ** 30 }, most)).toMatch(
    /can take one of/,
  );
});

it("says what the server is at, and where a domain leads", () => {
  const at = (state: BringState, at: string) => bringWords({ state, at, bytesRead: 0n, bytes: 0n });
  expect(at(BringState.LOOKING, "")).toMatch(/^We look into your backup/);
  expect(at(BringState.EMPTYING, "files")).toMatch(/being emptied/);
  expect(at(BringState.FILLING, "waiting")).toMatch(/waits for its turn/);
  expect(at(BringState.FILLING, "bakery_shop")).toBe("Your database bakery_shop is loaded.");
  expect(
    bringWords({ state: BringState.FILLING, at: "files", bytesRead: 1n << 30n, bytes: 2n << 30n }),
  ).toMatch(/^Your files are unpacked\. 1/);
  expect(placeWords(DomainPlace.HERE).tone).toBe("success");
  expect(placeWords(DomainPlace.ELSE).label).toBe("Go to your old host");
  expect(placeWords(DomainPlace.UNSPECIFIED).tone).toBe("neutral");
});
