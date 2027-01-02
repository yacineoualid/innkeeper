// SPDX-License-Identifier: AGPL-3.0-only

import { createFileRoute } from "@tanstack/react-router";
import { Question } from "../../components/support/own/Question.tsx";

export const Route = createFileRoute("/panel/help/$ticketId")({ component: OneQuestion });

function OneQuestion() {
  const { ticketId } = Route.useParams();
  return <Question key={ticketId} id={ticketId} />;
}
