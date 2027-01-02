// SPDX-License-Identifier: AGPL-3.0-only

import { start } from "../src/lib/start.tsx";
import { showTransport } from "./transport.ts";
import { visitor } from "./visitor.ts";
import "./styles.css";

// Who has come is read before the pages read their address.
visitor();
// The shop and the page for paying are no part of the panel.
if (/^\/(store|pay)(\/|$)/.test(location.pathname)) {
  const { startForStrangers } = await import("./strangers.tsx");
  startForStrangers(showTransport());
} else {
  start(showTransport());
}
