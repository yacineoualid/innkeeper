// SPDX-License-Identifier: AGPL-3.0-only

/** Key types for people, as the control plane accepts them (ADR-0024). */
const typeLabels: Record<string, string> = {
  "ssh-ed25519": "Ed25519",
  "ecdsa-sha2-nistp256": "ECDSA",
  "ecdsa-sha2-nistp384": "ECDSA",
  "ecdsa-sha2-nistp521": "ECDSA",
  "sk-ssh-ed25519@openssh.com": "Security key",
  "sk-ecdsa-sha2-nistp256@openssh.com": "Security key",
  "ssh-rsa": "RSA",
};

/** The command that connects to a project's user, with -p for another port than 22. */
export function sshCommand(user: string, host: string, port?: number): string {
  return port && port !== 22 ? `ssh -p ${port} ${user}@${host}` : `ssh ${user}@${host}`;
}

/** A key's type for people, such as "Ed25519". */
export function sshKeyTypeLabel(type: string): string {
  return typeLabels[type] ?? type;
}

/**
 * Why a pasted key cannot be sent, or undefined if the control plane should
 * check it. A private key is refused here, so it never leaves the browser.
 */
export function checkPublicKey(text: string): string | undefined {
  const t = text.trim();
  if (t === "") return "Paste a public key, such as the contents of ~/.ssh/id_ed25519.pub.";
  if (/PRIVATE KEY/.test(t) || t.startsWith("-----BEGIN")) {
    return "This is a private key: keep it secret, and paste the public key instead, from the file that ends in .pub.";
  }
  return undefined;
}

/** Why a key's name cannot be used, or undefined. */
export function checkKeyName(name: string): string | undefined {
  const n = name.trim();
  if (n === "") return "Enter a name for the key, such as the computer it is on.";
  if ([...n].length > 64) return "Use at most 64 characters.";
  // biome-ignore lint/suspicious/noControlCharactersInRegex: control characters are what it looks for
  if (/[\u0000-\u001f\u007f]/.test(n)) return "Use letters, digits, spaces and punctuation only.";
  return undefined;
}
