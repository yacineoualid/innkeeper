// SPDX-License-Identifier: AGPL-3.0-only

import { createFileRoute } from "@tanstack/react-router";
import { AccountPage } from "../../components/account/AccountPage.tsx";

export const Route = createFileRoute("/console/account")({ component: AccountPage });
