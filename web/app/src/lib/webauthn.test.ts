// SPDX-License-Identifier: AGPL-3.0-only

import { describe, expect, it } from "vitest";
import {
  assertionToJSON,
  describePasskeyError,
  fromBase64url,
  parseCreationOptions,
  parseRequestOptions,
  registrationToJSON,
  toBase64url,
} from "./webauthn.ts";

const bytes = (...values: number[]) => new Uint8Array(values);

describe("base64url", () => {
  it("round-trips every byte value and length", () => {
    const all = new Uint8Array(256).map((_, i) => i);
    for (let n = 0; n <= 8; n++) {
      expect(fromBase64url(toBase64url(all.slice(0, n)))).toEqual(all.slice(0, n));
    }
    expect(fromBase64url(toBase64url(all))).toEqual(all);
  });

  it("uses the URL-safe alphabet without padding", () => {
    expect(toBase64url(bytes(0xfb, 0xff))).toBe("-_8");
    expect(fromBase64url("-_8")).toEqual(bytes(0xfb, 0xff));
    expect(fromBase64url("-_8=")).toEqual(bytes(0xfb, 0xff));
  });
});

describe("options", () => {
  it("decodes creation options", () => {
    const options = parseCreationOptions(
      JSON.stringify({
        challenge: "AQID",
        rp: { id: "panel.example.com", name: "Innkeeper" },
        user: { id: "BAUG", name: "ada@example.com", displayName: "Ada" },
        pubKeyCredParams: [{ type: "public-key", alg: -7 }],
        excludeCredentials: [{ type: "public-key", id: "Bwg" }],
        authenticatorSelection: { residentKey: "required", userVerification: "required" },
      }),
    );
    expect(options.challenge).toEqual(bytes(1, 2, 3));
    expect(options.user.id).toEqual(bytes(4, 5, 6));
    expect(options.user.name).toBe("ada@example.com");
    expect(options.excludeCredentials?.[0]?.id).toEqual(bytes(7, 8));
    expect(options.authenticatorSelection?.residentKey).toBe("required");
  });

  it("decodes request options without an allow list", () => {
    const options = parseRequestOptions(
      JSON.stringify({ challenge: "CQo", rpId: "panel.example.com", userVerification: "required" }),
    );
    expect(options.challenge).toEqual(bytes(9, 10));
    expect(options.allowCredentials).toBeUndefined();
    expect(options.userVerification).toBe("required");
  });
});

function fakeCredential(response: object): PublicKeyCredential {
  return {
    id: "AQI",
    rawId: bytes(1, 2).buffer,
    type: "public-key",
    authenticatorAttachment: "platform",
    getClientExtensionResults: () => ({}),
    response,
  } as unknown as PublicKeyCredential;
}

describe("answers", () => {
  it("encodes a registration", () => {
    const json = JSON.parse(
      registrationToJSON(
        fakeCredential({
          clientDataJSON: bytes(3).buffer,
          attestationObject: bytes(4).buffer,
          getTransports: () => ["internal"],
        }),
      ),
    );
    expect(json).toEqual({
      id: "AQI",
      rawId: "AQI",
      type: "public-key",
      authenticatorAttachment: "platform",
      clientExtensionResults: {},
      response: { clientDataJSON: "Aw", attestationObject: "BA", transports: ["internal"] },
    });
  });

  it("encodes an assertion with its user handle", () => {
    const json = JSON.parse(
      assertionToJSON(
        fakeCredential({
          clientDataJSON: bytes(3).buffer,
          authenticatorData: bytes(5).buffer,
          signature: bytes(6).buffer,
          userHandle: bytes(7).buffer,
        }),
      ),
    );
    expect(json.response).toEqual({
      clientDataJSON: "Aw",
      authenticatorData: "BQ",
      signature: "Bg",
      userHandle: "Bw",
    });
  });
});

describe("describePasskeyError", () => {
  it("explains a cancelled request", () => {
    expect(describePasskeyError(new DOMException("cancelled", "NotAllowedError"))).toMatch(
      /cancelled/,
    );
  });

  it("leaves other errors alone", () => {
    expect(describePasskeyError(new Error("boom"))).toBeUndefined();
  });
});
