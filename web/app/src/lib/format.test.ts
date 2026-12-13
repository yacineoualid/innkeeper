// SPDX-License-Identifier: AGPL-3.0-only

import { describe, expect, it } from "vitest";
import { describeUserAgent, formatMoney, sentence } from "./format.ts";

describe("describeUserAgent", () => {
  it.each([
    ["Mozilla/5.0 (X11; Linux x86_64; rv:140.0) Gecko/20100101 Firefox/140.0", "Firefox on Linux"],
    [
      "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Safari/605.1.15",
      "Safari on macOS",
    ],
    [
      "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Safari/537.36 Edg/140.0.0.0",
      "Edge on Windows",
    ],
    [
      "Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) CriOS/140.0 Mobile/15E148 Safari/604.1",
      "Chrome on iOS",
    ],
    [
      "Mozilla/5.0 (Linux; Android 15) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0 Mobile Safari/537.36",
      "Chrome on Android",
    ],
    ["curl/8.0", "Unknown browser"],
    ["", "Unknown device"],
  ])("%s", (ua, want) => {
    expect(describeUserAgent(ua)).toBe(want);
  });
});

describe("sentence", () => {
  it.each([
    ["systemd is not running", "Systemd is not running."],
    ["Done!", "Done!"],
    [" already a sentence. ", "Already a sentence."],
    ["", ""],
  ])("%j", (text, want) => {
    expect(sentence(text)).toBe(want);
  });
});

describe("formatMoney", () => {
  it("writes euros", () => {
    expect(formatMoney(1299, "en-GB")).toBe("€12.99");
    expect(formatMoney(-120, "en-GB")).toBe("-€1.20");
  });
});
