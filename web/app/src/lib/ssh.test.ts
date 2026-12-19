// SPDX-License-Identifier: AGPL-3.0-only

import { describe, expect, it } from "vitest";
import { checkKeyName, checkPublicKey, sshKeyTypeLabel } from "./ssh.ts";

describe("ssh", () => {
  it("names key types", () => {
    expect(sshKeyTypeLabel("ssh-ed25519")).toBe("Ed25519");
    expect(sshKeyTypeLabel("sk-ssh-ed25519@openssh.com")).toBe("Security key");
    expect(sshKeyTypeLabel("ssh-new")).toBe("ssh-new");
  });

  it("refuses private keys before they leave the browser", () => {
    expect(checkPublicKey("")).toMatch(/Paste a public key/);
    expect(checkPublicKey("-----BEGIN OPENSSH PRIVATE KEY-----\nx")).toMatch(/private key/);
    expect(checkPublicKey("-----BEGIN RSA PRIVATE KEY-----")).toMatch(/private key/);
    expect(checkPublicKey("ssh-ed25519 AAAA ada@laptop")).toBeUndefined();
  });

  it("checks names", () => {
    expect(checkKeyName(" ")).toMatch(/Enter a name/);
    expect(checkKeyName("a".repeat(65))).toMatch(/64/);
    expect(checkKeyName("two\nlines")).toMatch(/letters/);
    expect(checkKeyName("Ada's laptop")).toBeUndefined();
  });
});
