// SPDX-License-Identifier: AGPL-3.0-only

import { start } from "../src/lib/start.tsx";
import { showTransport } from "./transport.ts";
import { visitor } from "./visitor.ts";
import "./styles.css";

// Who has come is read before the pages read their address.
visitor();
start(showTransport());
