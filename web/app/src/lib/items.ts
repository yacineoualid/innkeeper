// SPDX-License-Identifier: AGPL-3.0-only

import { useNavigate } from "@tanstack/react-router";
import { type ProjectSection, projectPath, sectionParams } from "./projects.ts";

/**
 * Opens one thing of a section, such as a mailbox by its address, or closes it. What is open stands in the address: so
 * the browser's button leads back, and a link leads to it.
 */
export function useItem(projectId: string, section: ProjectSection) {
  const navigate = useNavigate();
  return (item?: string, { instead = false }: { instead?: boolean } = {}) =>
    void navigate({
      to: projectPath,
      params: { ...sectionParams(projectId, section), item },
      // The list stays where it is.
      resetScroll: false,
      replace: instead,
    });
}
