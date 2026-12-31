// SPDX-License-Identifier: AGPL-3.0-only

import { createContext, useContext } from "react";
import type { NavGroup } from "./nav.ts";

/** The menu beside the page, for a page that sorts by its groups. */
export const MenuHere = createContext<NavGroup[]>([]);

export const useMenuHere = () => useContext(MenuHere);
