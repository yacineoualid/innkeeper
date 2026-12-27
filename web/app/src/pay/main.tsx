// SPDX-License-Identifier: AGPL-3.0-only

// The page for paying is a page of its own, with rules of its own for the browser (ADR-0049):
// it runs the payment service's program, so it has nothing of the panel, and can call one
// service of the control plane alone.

import { createClient } from "@connectrpc/connect";
import { createTransport, PayService, RPC_PATH } from "@innkeeper/api";
import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import "../styles.css";
import { PayPage } from "./PayPage.tsx";

const root = document.getElementById("root");
if (!root) throw new Error("missing #root element");

// /pay/TOKEN, and what the payment service adds when it sends somebody back.
const token = location.pathname.split("/")[2] ?? "";
const back = new URLSearchParams(location.search).has("redirect_status");
if (location.search) history.replaceState(null, "", location.pathname);

createRoot(root).render(
  <StrictMode>
    <PayPage
      token={token}
      back={back}
      client={createClient(PayService, createTransport(RPC_PATH))}
    />
  </StrictMode>,
);
