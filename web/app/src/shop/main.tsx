// SPDX-License-Identifier: AGPL-3.0-only

// The shop is a page of its own, as that for paying is (ADR-0051, decision 8): it has nothing of
// the panel, and can call three services of the control plane alone: for the shop, for help pages and for news. Each part of it is loaded
// anew, as only the page for ordering may run the payment service's program.

import { createClient } from "@connectrpc/connect";
import {
  createTransport,
  HelpPageService,
  NewsService,
  RPC_PATH,
  ShopService,
} from "@innkeeper/api";
import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import "../styles.css";
import { ShopApp } from "./ShopApp.tsx";

const root = document.getElementById("root");
if (!root) throw new Error("missing #root element");

const transport = createTransport(RPC_PATH);

createRoot(root).render(
  <StrictMode>
    <ShopApp
      path={location.pathname}
      search={location.search}
      client={createClient(ShopService, transport)}
      help={createClient(HelpPageService, transport)}
      news={createClient(NewsService, transport)}
    />
  </StrictMode>,
);
