// SPDX-License-Identifier: AGPL-3.0-only

import { notFound } from "@tanstack/react-router";

/**
 * Keeps the prototypes (docs/design-system.md) out of real installations,
 * where strangers would find a shop with made-up prices at somebody's address.
 * "make dev-web" shows them.
 */
export function onlyInDevelopment(development = import.meta.env.DEV) {
  if (!development) throw notFound();
}
