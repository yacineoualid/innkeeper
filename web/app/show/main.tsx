// SPDX-License-Identifier: AGPL-3.0-only

import { wearIt } from "./face.ts";
import { showTransport } from "./transport.ts";
import { visitor } from "./visitor.ts";
import "./styles.css";
import "./nordlicht.css";

// Who has come is read before the pages read their address.
const who = visitor();
const alone = /^\/(store|pay)(\/|$)/.test(location.pathname);
if (who === "mara" || alone) wearIt();
// The shop and the page for paying are no part of the panel. Nothing here waits for what it loads: that
// shares parts with this file, and would wait for it in turn.
if (alone) {
  void import("./strangers.tsx").then((m) => m.startForStrangers(showTransport()));
} else {
  void import("../src/lib/start.tsx").then((m) => m.start(showTransport()));
}
