// SPDX-License-Identifier: AGPL-3.0-only

import { SignInService, SparedReason } from "@innkeeper/api";

const services: Record<SignInService, string> = {
  [SignInService.UNSPECIFIED]: "Something else",
  [SignInService.SSH]: "SSH",
  [SignInService.PANEL]: "The panel",
  [SignInService.SERVERS]: "Joining as a server",
  [SignInService.MAIL]: "Mailboxes",
  [SignInService.FTP]: "FTP",
};

/** What somebody tried to sign in to, with the server where that says more. */
export function signInName(service: SignInService, server = ""): string {
  const name = services[service] ?? services[SignInService.UNSPECIFIED];
  return server ? `${name} on ${server}` : name;
}

const reasons: Record<SparedReason, string> = {
  [SparedReason.UNSPECIFIED]: "It is never banned",
  [SparedReason.SERVER]: "It is one of your servers",
  [SparedReason.LISTED]: "It is on your list",
  [SparedReason.PANEL]: "An administrator signed in to the panel from there",
  [SparedReason.SSH]: "Somebody signed in over SSH from there",
  [SparedReason.OLD_SERVER]: "It is an old server, which leads visitors and mail on to here",
};

export const sparedReason = (r: SparedReason) => reasons[r] ?? reasons[SparedReason.UNSPECIFIED];
