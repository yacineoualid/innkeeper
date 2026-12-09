// SPDX-License-Identifier: AGPL-3.0-only

// Passkey helpers. The control plane sends WebAuthn options as JSON, with
// binary values in base64url, and expects the browser's answer in the same
// JSON form. These helpers convert between that form and the browser API by
// hand, because the WebAuthn Level 3 JSON methods are not in every browser.

/** Encodes bytes as base64url without padding. */
export function toBase64url(bytes: ArrayBuffer | Uint8Array): string {
  const view = bytes instanceof Uint8Array ? bytes : new Uint8Array(bytes);
  let binary = "";
  for (const b of view) binary += String.fromCharCode(b);
  return btoa(binary).replaceAll("+", "-").replaceAll("/", "_").replace(/=+$/, "");
}

/** Decodes base64url, with or without padding. */
export function fromBase64url(text: string): Uint8Array<ArrayBuffer> {
  const base64 = text.replaceAll("-", "+").replaceAll("_", "/");
  const binary = atob(base64.padEnd(base64.length + ((4 - (base64.length % 4)) % 4), "="));
  const bytes = new Uint8Array(binary.length);
  for (let i = 0; i < binary.length; i++) bytes[i] = binary.charCodeAt(i);
  return bytes;
}

interface DescriptorJSON {
  id: string;
  type: PublicKeyCredentialType;
  transports?: AuthenticatorTransport[];
}

function descriptors(
  list: DescriptorJSON[] | undefined,
): PublicKeyCredentialDescriptor[] | undefined {
  return list?.map((d) => ({ ...d, id: fromBase64url(d.id) }));
}

/** Converts creation options JSON for navigator.credentials.create(). */
export function parseCreationOptions(json: string): PublicKeyCredentialCreationOptions {
  const o = JSON.parse(json);
  return {
    ...o,
    challenge: fromBase64url(o.challenge),
    user: { ...o.user, id: fromBase64url(o.user.id) },
    excludeCredentials: descriptors(o.excludeCredentials),
  };
}

/** Converts request options JSON for navigator.credentials.get(). */
export function parseRequestOptions(json: string): PublicKeyCredentialRequestOptions {
  const o = JSON.parse(json);
  return {
    ...o,
    challenge: fromBase64url(o.challenge),
    allowCredentials: descriptors(o.allowCredentials),
  };
}

/** Encodes a new passkey as RegistrationResponseJSON. */
export function registrationToJSON(credential: PublicKeyCredential): string {
  const response = credential.response as AuthenticatorAttestationResponse;
  return JSON.stringify({
    id: credential.id,
    rawId: toBase64url(credential.rawId),
    type: credential.type,
    authenticatorAttachment: credential.authenticatorAttachment ?? undefined,
    clientExtensionResults: credential.getClientExtensionResults(),
    response: {
      clientDataJSON: toBase64url(response.clientDataJSON),
      attestationObject: toBase64url(response.attestationObject),
      transports: response.getTransports?.() ?? [],
    },
  });
}

/** Encodes a passkey's answer as AuthenticationResponseJSON. */
export function assertionToJSON(credential: PublicKeyCredential): string {
  const response = credential.response as AuthenticatorAssertionResponse;
  return JSON.stringify({
    id: credential.id,
    rawId: toBase64url(credential.rawId),
    type: credential.type,
    authenticatorAttachment: credential.authenticatorAttachment ?? undefined,
    clientExtensionResults: credential.getClientExtensionResults(),
    response: {
      clientDataJSON: toBase64url(response.clientDataJSON),
      authenticatorData: toBase64url(response.authenticatorData),
      signature: toBase64url(response.signature),
      userHandle: response.userHandle ? toBase64url(response.userHandle) : undefined,
    },
  });
}

/** Whether this browser can use passkeys at all. */
export function passkeysSupported(): boolean {
  return typeof window !== "undefined" && "PublicKeyCredential" in window && window.isSecureContext;
}

/** Creates a passkey and returns the browser's answer as JSON. */
export async function createPasskey(optionsJSON: string): Promise<string> {
  const credential = await navigator.credentials.create({
    publicKey: parseCreationOptions(optionsJSON),
  });
  return registrationToJSON(asPublicKey(credential));
}

/** Asks for a passkey and returns the browser's answer as JSON. */
export async function getPasskey(optionsJSON: string): Promise<string> {
  const credential = await navigator.credentials.get({
    publicKey: parseRequestOptions(optionsJSON),
  });
  return assertionToJSON(asPublicKey(credential));
}

function asPublicKey(credential: Credential | null): PublicKeyCredential {
  if (credential?.type !== "public-key") throw new Error("The browser returned no passkey.");
  return credential as PublicKeyCredential;
}

/** Explains a browser WebAuthn error in plain words, or returns undefined. */
export function describePasskeyError(error: unknown): string | undefined {
  if (!(error instanceof DOMException)) return undefined;
  switch (error.name) {
    case "NotAllowedError":
      return "The passkey request was cancelled or timed out. Try again when you are ready.";
    case "InvalidStateError":
      return "This device already has a passkey for this account.";
    case "SecurityError":
      return "Passkeys work only on the panel's own address, over HTTPS (or on localhost).";
    case "NotSupportedError":
      return "This browser or device cannot create this kind of passkey.";
    default:
      return undefined;
  }
}
