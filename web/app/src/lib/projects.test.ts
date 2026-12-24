// SPDX-License-Identifier: AGPL-3.0-only

import { describe, expect, it } from "vitest";
import { projectSection, projectSections, sectionParams } from "./projects.ts";

describe("projectSection", () => {
  it("finds a section by the last part of the address", () => {
    expect(projectSection(undefined)).toBe("overview");
    expect(projectSection("")).toBe("overview");
    for (const s of projectSections) expect(projectSection(s.id)).toBe(s.id);
    expect(projectSection("settings")).toBeUndefined();
    expect(projectSection("Sites")).toBeUndefined();
  });

  it("gives the overview the project's own address", () => {
    expect(sectionParams("a1", "overview")).toEqual({ projectId: "a1", section: undefined });
    expect(sectionParams("a1", "sites")).toEqual({ projectId: "a1", section: "sites" });
  });
});
