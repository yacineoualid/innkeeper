// SPDX-License-Identifier: AGPL-3.0-only

import { createTransport, RPC_PATH } from "@innkeeper/api";
import { noteChange } from "./lib/changes.ts";
import { sendLook } from "./lib/look.ts";
import { start } from "./lib/start.tsx";
import { noteVersion } from "./lib/version.ts";
import "./styles.css";

start(createTransport(RPC_PATH, [noteVersion, sendLook, noteChange]));
