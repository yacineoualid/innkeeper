// SPDX-License-Identifier: AGPL-3.0-only

import type { GetCurrentUserResponse } from "@innkeeper/api";
import { useNavigate } from "@tanstack/react-router";
import { useEffect } from "react";
import { homeOf } from "../lib/session.ts";

/** Leads the signed-in user to where they start. */
export function GoHome({ me }: { me: GetCurrentUserResponse }) {
  const navigate = useNavigate();
  const home = homeOf(me);
  useEffect(() => void navigate({ to: home, replace: true }), [navigate, home]);
  return null;
}
