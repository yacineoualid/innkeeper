// SPDX-License-Identifier: AGPL-3.0-only

import { fromJsonString, toJsonString } from "@bufbuild/protobuf";
import { type Face, FaceSchema } from "@innkeeper/api";
import { createContext, useContext } from "react";

/**
 * How the host looks to whoever has this page (ADR-0067): innkeeper-core writes it into the page, by
 * the address where somebody asks for it. Undefined where Innkeeper has its own name and look: in the
 * console, and as long as nobody has said who the host is.
 */
export function readFace(from: ParentNode = document): Face | undefined {
  const content = from.querySelector<HTMLMetaElement>('meta[name="ik-brand"]')?.content;
  return content ? parseFace(content) : undefined;
}

export function parseFace(json: string): Face | undefined {
  try {
    return fromJsonString(FaceSchema, json, { ignoreUnknownFields: true });
  } catch {
    return undefined; // a page of another version
  }
}

export const writeFace = (face: Face) => toJsonString(FaceSchema, face);

/** Whether a face says anything of its own. */
export const hasLook = (f: Face | undefined): f is Face => !!f && !!(f.name || f.color || f.logo);

const page = readFace();

/** That of the page, unless a frame says otherwise. */
export const FaceContext = createContext<Face | undefined>(hasLook(page) ? page : undefined);
export const pageFace = page;

export const useFace = () => useContext(FaceContext);

const colorsId = "ik-brand-colors";
/** What the page itself came with, for going back to it. */
const own = { title: "Innkeeper", icon: "/favicon.svg", kind: "image/svg+xml" };

/**
 * Has the document look like a brand, or like Innkeeper: for whoever goes from the console to the
 * panel and back without loading a page anew, and for a look at the panel of a customer.
 */
export function wear(face: Face | undefined, doc: Document = document) {
  const link = doc.getElementById(colorsId) as HTMLLinkElement | null;
  if (face) doc.documentElement.dataset.brand = "";
  else delete doc.documentElement.dataset.brand;
  if (!face?.stylesheet) link?.remove();
  else if (link?.getAttribute("href") !== face.stylesheet) {
    const next = doc.createElement("link");
    next.id = colorsId;
    next.rel = "stylesheet";
    next.href = face.stylesheet;
    link?.remove();
    doc.head.append(next);
  }
  doc.title = face?.name || own.title;
  for (const old of doc.head.querySelectorAll('link[rel="icon"]')) old.remove();
  const icon = doc.createElement("link");
  icon.rel = "icon";
  icon.type = face?.icon ? "image/png" : own.kind;
  icon.href = face ? iconOf(face) : own.icon;
  doc.head.append(icon);
}

/** A picture for a square: the brand's own, or the first letter of its name on its colour. */
export function iconOf(face: Face): string {
  if (face.icon) return face.icon.url;
  const letter = [...face.name][0]?.toUpperCase();
  if (!letter) return own.icon;
  return `/brand/letter/${(face.color || "#76232F").slice(1)}/${encodeURIComponent(letter)}.svg`;
}

/** The pages that are Innkeeper's at every address: those of the staff. */
export const isOurs = (path: string) =>
  path === "/console" || path.startsWith("/console/") || path === "/setup";
