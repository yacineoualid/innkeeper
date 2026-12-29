// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { type Face, FaceSchema } from "@innkeeper/api";
import { render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { FaceContext } from "../lib/brand.ts";
import { setThemePreference } from "../lib/theme.ts";
import { HostName, Logo } from "./Logo.tsx";
import { RunsOn } from "./RunsOn.tsx";

const logo = { url: "/brand/picture/light.png", width: 480, height: 160 };
const logoDark = { url: "/brand/picture/dark.png", width: 480, height: 160 };

function show(face?: Face) {
  return render(
    <FaceContext value={face}>
      <Logo />
      <HostName>the name</HostName>
      <RunsOn />
    </FaceContext>,
  );
}

describe("Logo", () => {
  afterEach(() => setThemePreference("system"));

  it("is ours where there is no brand", () => {
    show();
    expect(screen.getByAltText("Innkeeper")).toBeVisible();
    expect(screen.getByText("the name")).toBeVisible();
    expect(screen.queryByText(/Runs on/)).toBeNull();
  });

  it("is the brand's, for the ground that it is on", () => {
    setThemePreference("light");
    const face = create(FaceSchema, { name: "Blue", logo, logoDark, saysInnkeeper: true });
    const { unmount } = show(face);
    expect(screen.getAllByAltText("Blue").map((i) => i.getAttribute("src"))).toEqual([
      logo.url,
      logo.url,
    ]);
    expect(screen.queryByText("the name")).toBeNull();
    expect(screen.getByRole("link", { name: "Innkeeper" })).toBeVisible();
    unmount();
    setThemePreference("dark");
    show(face);
    expect(screen.getAllByAltText("Blue")[0]).toHaveAttribute("src", logoDark.url);
  });

  it("is the name in letters if there is no picture", () => {
    show(create(FaceSchema, { name: "Blue Hosting" }));
    expect(screen.getByText("Blue Hosting")).toBeVisible();
    expect(screen.getByText("the name")).toBeVisible();
    expect(screen.queryByRole("img")).toBeNull();
    expect(screen.queryByText(/Runs on/)).toBeNull();
  });
});
