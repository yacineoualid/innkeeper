// SPDX-License-Identifier: AGPL-3.0-only

import { host } from "./answers/front.ts";

/**
 * The pages that strangers see have the host's name and colour (ADR-0067): innkeeper-core writes them into
 * each page, as this does here. It has to be there before the pages read it.
 */
export const face = { name: host, color: "#1D4F6E", saysInnkeeper: true };

export function wearIt() {
  const meta = document.createElement("meta");
  meta.name = "ik-brand";
  meta.content = JSON.stringify(face);
  document.head.append(meta);
  document.documentElement.dataset.brand = "";
}
