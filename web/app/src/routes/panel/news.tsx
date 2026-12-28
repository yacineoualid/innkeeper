// SPDX-License-Identifier: AGPL-3.0-only

import { createFileRoute } from "@tanstack/react-router";
import { AllNews } from "../../components/answers/News.tsx";

export const Route = createFileRoute("/panel/news")({ component: AllNews });
