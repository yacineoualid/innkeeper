// SPDX-License-Identifier: AGPL-3.0-only

import { createFileRoute } from "@tanstack/react-router";
import { Help } from "../../components/support/own/Help.tsx";

export const Route = createFileRoute("/panel/help/")({ component: Help });
