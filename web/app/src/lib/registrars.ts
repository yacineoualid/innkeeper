// SPDX-License-Identifier: AGPL-3.0-only

import { RegistrarKind } from "@innkeeper/api";

/** What the console says of a registrar. */
export interface RegistrarInfo {
  kind: RegistrarKind;
  name: string;
  site: string;
  about: string;
  /** What it calls the name and the secret with which one signs in, and both together. */
  usernameLabel: string;
  secretLabel: string;
  both: string;
  /** The button to replace the secret. */
  replace: string;
  /** Where to get them, for a real account and for one to try out. */
  steps: string[];
  trialSteps: string[];
}

/** The registrars that Innkeeper knows, in the order in which they are shown. */
export const registrars: RegistrarInfo[] = [
  {
    kind: RegistrarKind.OPENPROVIDER,
    name: "Openprovider",
    site: "https://www.openprovider.com/",
    about: "in the Netherlands, with many endings of European countries",
    usernameLabel: "Name",
    secretLabel: "Password",
    both: "the name and the password",
    replace: "Replace the password…",
    steps: [
      "At Openprovider, open Account overview, then Contact persons, and add one for Innkeeper alone.",
      "On its page, under API, turn the access on. If you allow only some addresses there, add that of this server.",
      "Enter its name and password here.",
    ],
    trialSteps: [
      "Openprovider has a place of its own for trying out, at cp.sandbox.openprovider.nl. You need another account there.",
      "Add a contact person for Innkeeper there, under Account overview, and turn on the access under API.",
      "Enter its name and password here. Moving domains cannot be tried there.",
    ],
  },
  {
    kind: RegistrarKind.OPENSRS,
    name: "OpenSRS",
    site: "https://opensrs.com/",
    about: "of Tucows in Canada, strong in North America",
    usernameLabel: "Reseller name",
    secretLabel: "Key",
    both: "the reseller name and the key",
    replace: "Replace the key…",
    steps: [
      "In the control panel for resellers, open Account Settings, and generate a key under API settings.",
      "Add the address of this server to those that may call, on the same page. OpenSRS takes calls from no others.",
      "Enter the name with which you sign in there, and the key.",
    ],
    trialSteps: [
      "OpenSRS has a place of its own for trying out, called Horizon. Open its control panel for resellers, and generate a key there, under Account Settings, API settings.",
      "Enter the name with which you sign in there, and that key. Getting back a domain that ran out cannot be tried there.",
    ],
  },
];

/** What there is to say of one kind. */
export function registrarInfo(kind: RegistrarKind): RegistrarInfo {
  const found = registrars.find((r) => r.kind === kind);
  if (!found) throw new Error(`no registrar of the kind ${kind}`);
  return found;
}
