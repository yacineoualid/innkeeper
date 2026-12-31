// SPDX-License-Identifier: AGPL-3.0-only

import type { Site } from "@innkeeper/api";
import { useNavigate, useRouterState } from "@tanstack/react-router";
import { useRef } from "react";
import { joinPath } from "./files.ts";
import { filesOf } from "./glance.ts";
import { publicFolder } from "./ownfiles.ts";

/** Where somebody is among the files of a project: in a folder, perhaps with one of its files, or with that in the editor. */
export interface FilesAt {
  /** From the home, "" for the home itself. */
  folder: string;
  /** The name of what is chosen in it. */
  file?: string;
  edit?: boolean;
}

declare module "@tanstack/react-router" {
  interface HistoryState {
    /** Not in the address, as the names of files are nobody's business: addresses are in logs. */
    files?: FilesAt;
  }
}

const isHere = /^\/panel\/projects\/[^/]+\/files\/?$/;

/**
 * Where somebody is, and the way to elsewhere. The browser's button leads back through the folders. While another page
 * is open, it stays as it was, with uploads that go on.
 */
export function useFilesAt(): [at: FilesAt | undefined, go: (to: FilesAt) => void] {
  const { state, here } = useRouterState({
    select: (s) => ({
      state: s.location.state.files,
      here: isHere.test(s.location.pathname) || s.location.pathname === "/",
    }),
    structuralSharing: true,
  });
  const last = useRef(state);
  if (here) last.current = state;
  const at = last.current;
  const navigate = useNavigate();
  return [
    at,
    (to) =>
      void navigate({
        to: ".",
        search: true,
        // One chosen after the other in the same folder is one step back.
        replace: to.folder === at?.folder && !!to.file && !!at.file && !at.edit && !to.edit,
        resetScroll: false,
        state: (was) => ({ ...was, files: to }),
      }),
  ];
}

/** A folder that people look for: that of a site, or all of them. */
export interface Place {
  name: string;
  root: string;
  /** What opens: of a site, the folder that visitors see. */
  opens: string;
}

export const placesOf = (sites: Pick<Site, "name" | "documentRoot" | "folder">[]): Place[] =>
  sites.map((s) => ({ name: s.name, root: filesOf(s), opens: publicFolder(s) }));

/** The place in which a folder is: the closest, if one is within another. None for what belongs to no site. */
export const placeOf = (places: Place[], folder: string): Place | undefined =>
  places
    .filter((p) => p.root !== "" && (folder === p.root || folder.startsWith(`${p.root}/`)))
    .sort((a, b) => b.root.length - a.root.length)[0];

/** The steps to a folder, from the place that it is in. */
export function stepsTo(folder: string, place?: Place): { label: string; path: string }[] {
  const steps = [{ label: place?.name ?? "All files", path: place?.root ?? "" }];
  const rest = place ? folder.slice(place.root.length + 1) : folder;
  let at = place?.root ?? "";
  for (const part of rest.split("/").filter(Boolean)) {
    at = joinPath(at, part);
    steps.push({ label: part, path: at });
  }
  return steps;
}
