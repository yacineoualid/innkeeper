// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { createRouterTransport } from "@connectrpc/connect";
import { BrandService, ListBrandsResponseSchema } from "@innkeeper/api";
import { fireEvent, screen } from "@testing-library/react";
import { useState } from "react";
import { describe, expect, it } from "vitest";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { ForBrands, useForBrands } from "./ForBrands.tsx";

const server = (names: string[]) =>
  createRouterTransport(({ service }) => {
    service(BrandService, {
      listBrands: () =>
        create(ListBrandsResponseSchema, {
          brands: names.map((name, i) => ({ id: `b${i}`, first: i === 0, name })),
        }),
    });
  });

let chosen: string[] = [];

function Chooser({ from }: { from: string[] }) {
  const [ids, setIds] = useState(from);
  const words = useForBrands();
  chosen = ids;
  return (
    <>
      <p>It is {words(ids) ?? "for all"}</p>
      <ForBrands value={ids} onChange={setIds} />
    </>
  );
}

describe("for which brands something is", () => {
  it("has nothing to choose with one brand", async () => {
    renderWithApi(<Chooser from={[]} />, server(["Ada Hosting"]));
    expect(await screen.findByText("It is for all")).toBeVisible();
    expect(screen.queryByText("For which brands")).toBeNull();
  });

  it("is for all, or for some, and never for none by accident", async () => {
    const { container } = renderWithApi(<Chooser from={[]} />, server(["", "Blue", "Red"]));
    const all = await screen.findByLabelText("All of them");
    expect(all).toBeChecked();
    expect(screen.queryByLabelText("Blue")).toBeNull();
    fireEvent.click(all);
    fireEvent.click(screen.getByLabelText("Your own"));
    expect(screen.getByText("It is for Blue and Red")).toBeVisible();
    fireEvent.click(screen.getByLabelText("Red"));
    expect(chosen).toEqual(["b1"]);
    expect(screen.getByLabelText("Blue")).toBeDisabled();
    await expectAccessible(container);
    fireEvent.click(all);
    expect(chosen).toEqual([]);
  });

  it("keeps a brand that is gone until somebody takes it out", async () => {
    renderWithApi(<Chooser from={["old"]} />, server(["", "Blue"]));
    expect(await screen.findByText("It is for a brand that is gone")).toBeVisible();
    fireEvent.click(screen.getByLabelText("Blue"));
    fireEvent.click(screen.getByLabelText("A brand that is gone"));
    expect(chosen).toEqual(["b1"]);
  });
});
