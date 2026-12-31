// SPDX-License-Identifier: AGPL-3.0-only

import type { Connect, Plugin } from "vite";

/**
 * The websites of the show house: made-up first pages, each of which the panel shows small. In an
 * installation, the control plane has the picture of a site at the same address (ADR-0079).
 */
interface Page {
  ground: string;
  ink: string;
  strong: string;
  name: string;
  menu: string[];
  title: string;
  text: string;
  cards: [name: string, colour: string][];
}

const pages: Record<string, Page> = {
  "annas-tulips-shop": {
    ground: "#FFF8F1",
    ink: "#3B2020",
    strong: "#B4304A",
    name: "Annas Tulips",
    menu: ["Bulbs", "Bunches", "Gifts", "Basket"],
    title: "Tulips, sent the morning they are cut",
    text: "From our field behind the dunes, in paper and not in plastic.",
    cards: [
      ["Queen of Night", "#4A2744"],
      ["Apricot Parrot", "#E99A6B"],
      ["White Triumphator", "#D9DEC9"],
      ["Red Riding Hood", "#C23A35"],
    ],
  },
  "annas-tulips-journal": {
    ground: "#F4F7F2",
    ink: "#20302A",
    strong: "#2F6B4F",
    name: "Journal",
    menu: ["Field", "Kitchen", "Letters"],
    title: "What the frost did to the early ones",
    text: "Eleven nights below zero, and what came up all the same. With pictures from the third row.",
    cards: [
      ["The third row", "#8FB08A"],
      ["Bulbs in jars", "#C9B27C"],
      ["A letter from Lisse", "#7F9DB5"],
    ],
  },
  "annas-tulips-weddings": {
    ground: "#FBF6F8",
    ink: "#3A2A33",
    strong: "#8A4B6B",
    name: "Tulips for weddings",
    menu: ["Tables", "Bouquets", "Prices"],
    title: "Your day, in the colours of May",
    text: "Forty tables or four: we bring the flowers, and take the vases home again.",
    cards: [
      ["Round tables", "#E3B7C6"],
      ["The bouquet", "#B9849B"],
      ["The arch", "#D8CBB4"],
    ],
  },
  "praxis-dr-vogt-website": {
    ground: "#F3F8FA",
    ink: "#17313B",
    strong: "#1F6F86",
    name: "Praxis Dr. Vogt",
    menu: ["Hours", "Team", "Way here", "Appointment"],
    title: "We are here from half past seven",
    text: "Without an appointment until ten. In the holidays, the practice in Lindenstrasse stands in.",
    cards: [
      ["Hours", "#9CC3CF"],
      ["Appointment", "#5E9DAF"],
      ["Way here", "#C8D9C4"],
    ],
  },
};

const plain = (s: string) => s.replace(/&/g, "&amp;").replace(/</g, "&lt;");

function html(p: Page): string {
  return `<!doctype html><html lang="en"><meta charset="utf-8"><title>${plain(p.name)}</title>
<style>
*{box-sizing:border-box}body{margin:0;background:${p.ground};color:${p.ink};font:22px/1.45 Georgia,serif}
header{display:flex;justify-content:space-between;align-items:center;padding:34px 72px}
header b{font-size:32px}nav{display:flex;gap:36px;font:19px system-ui,sans-serif}
main{padding:38px 72px}h1{font-size:68px;line-height:1.08;margin:0;max-width:14em}
p{max-width:30em}a{display:inline-block;background:${p.strong};color:#fff;padding:16px 30px;border-radius:99px;font:600 20px system-ui,sans-serif}
ul{list-style:none;margin:44px 0 0;padding:0;display:grid;grid-auto-flow:column;gap:26px}
li{border-radius:18px;height:240px;padding:22px;display:flex;align-items:flex-end;color:#fff;font-weight:600;text-shadow:0 1px 6px #0008}
</style>
<header><b>${plain(p.name)}</b><nav>${p.menu.map((m) => `<span>${plain(m)}</span>`).join("")}</nav></header>
<main><h1>${plain(p.title)}</h1><p>${plain(p.text)}</p><a>${plain(p.menu[0] ?? "")}</a>
<ul>${p.cards.map(([name, colour]) => `<li style="background:${colour}">${plain(name)}</li>`).join("")}</ul></main></html>`;
}

/** Serves them, as innkeeper-core does: in a frame, and with nothing in it that runs. */
export function pictures(): Plugin {
  const serve = (middlewares: Connect.Server) => {
    middlewares.use((req, res, next) => {
      const id = /^\/picture\/([^/?]+)/.exec(req.url ?? "")?.[1];
      if (id === undefined) return next();
      const page = pages[decodeURIComponent(id)];
      res.statusCode = page ? 200 : 404;
      res.setHeader("Content-Type", "text/html; charset=utf-8");
      res.setHeader(
        "Content-Security-Policy",
        "sandbox; default-src 'none'; style-src 'unsafe-inline'",
      );
      res.end(page ? html(page) : "");
    });
  };
  return {
    name: "innkeeper-show-pictures",
    configureServer: (server) => serve(server.middlewares),
    configurePreviewServer: (server) => serve(server.middlewares),
  };
}
