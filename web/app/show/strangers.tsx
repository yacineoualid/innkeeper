// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { createClient, type Transport } from "@connectrpc/connect";
import { FaceSchema, HelpPageService, NewsService, PayService, ShopService } from "@innkeeper/api";
import { type ReactNode, StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { FaceContext } from "../src/lib/brand.ts";
import { PayPage } from "../src/pay/PayPage.tsx";
import { ShopApp } from "../src/shop/ShopApp.tsx";
import { host } from "./answers/front.ts";
import "./nordlicht.css";

/** The pages that are the host's alone have their name and their colour (ADR-0067). */
const face = create(FaceSchema, { name: host, color: "#1D4F6E", saysInnkeeper: true });

/** Fields for a card that look like those of a payment service, which nobody loads here. */
function drawnHere() {
  window.Stripe = () => ({
    elements: () => ({
      create: () => ({
        mount: (at: HTMLElement) => {
          const field = (label: string) =>
            `<label style="display:flex;flex:1;min-width:0;flex-direction:column;gap:6px;font-size:14px;font-weight:500">${label}<input style="width:100%;height:44px;border:1px solid var(--ik-line-strong);border-radius:8px;background:var(--ik-surface);padding:0 12px" /></label>`;
          at.innerHTML = `<div style="display:flex;flex-direction:column;gap:14px">${field("Card number")}<div style="display:flex;gap:14px">${field("Expires")}${field("Check digits")}</div></div>`;
        },
        unmount: () => {},
        on: (event: string, then: (e: object) => void) => {
          if (event === "ready") queueMicrotask(() => then({}));
        },
      }),
      submit: async () => ({}),
      update: () => ({}),
    }),
    confirmPayment: async () => ({}),
    confirmSetup: async () => ({}),
  });
}

/** Starts the pages that are not a part of the panel: the shop, and the one for paying a bill. */
export function startForStrangers(transport: Transport) {
  drawnHere();
  const root = document.getElementById("root");
  if (!root) throw new Error("missing #root element");
  document.documentElement.dataset.brand = "";
  let page: ReactNode = (
    <ShopApp
      path={location.pathname}
      search={location.search}
      client={createClient(ShopService, transport)}
      help={createClient(HelpPageService, transport)}
      news={createClient(NewsService, transport)}
    />
  );
  if (location.pathname.startsWith("/pay/"))
    page = (
      <PayPage
        token={location.pathname.split("/")[2] ?? ""}
        back={false}
        client={createClient(PayService, transport)}
      />
    );
  createRoot(root).render(
    <StrictMode>
      <FaceContext value={face}>{page}</FaceContext>
    </StrictMode>,
  );
}
