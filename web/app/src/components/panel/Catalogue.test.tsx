// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  CatalogAppSchema,
  CatalogService,
  type InstallCatalogAppRequest,
  InstallCatalogAppResponseSchema,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { CatalogueCard } from "./Catalogue.tsx";

const mib = 1n << 20n;
const ghost = create(CatalogAppSchema, {
  id: "ghost",
  name: "Ghost",
  summary: "A blog and newsletter, with an editor and members.",
  website: "https://ghost.org",
  licence: "MIT",
  revision: 1,
  memoryBytes: 700n * mib,
  diskBytes: 1800n * mib,
  setup: { path: "/ghost", text: "Make your account there now." },
});

function api({ freeDiskBytes = 9000n * mib, previewDomain = "", refuse = false } = {}) {
  const calls: InstallCatalogAppRequest[] = [];
  const transport = createRouterTransport(({ service }) => {
    service(CatalogService, {
      listCatalogApps: () => ({
        apps: [ghost, { ...ghost, id: "umami", name: "Umami" }],
        freeDiskBytes,
      }),
      installCatalogApp: (req) => {
        calls.push(req);
        if (refuse) throw new ConnectError("the domain is taken", Code.AlreadyExists);
        return create(InstallCatalogAppResponseSchema, {
          app: { id: "c1", name: req.name },
          site: {
            name: req.name,
            previewDomain,
            domains: req.domain ? [{ name: req.domain, primary: true }] : [],
          },
        });
      },
    });
  });
  return { calls, transport };
}

const card = (props: { canManage?: boolean; memoryLimit?: bigint } = {}) => (
  <CatalogueCard projectId="a1" memoryLimit={4096n * mib} canManage {...props} />
);

describe("CatalogueCard", () => {
  it("lists the apps with what they need", async () => {
    const { transport } = api();
    const { container } = renderWithApi(card(), transport);
    const list = await screen.findByRole("list", { name: "App catalogue" });
    expect(within(list).getAllByRole("listitem")).toHaveLength(2);
    expect(list).toHaveTextContent("About 700 MiB of memory and 1.8 GiB of disk space");
    expect(within(list).getByRole("link", { name: "Ghost's website" })).toHaveAttribute(
      "href",
      "https://ghost.org",
    );
    await expectAccessible(container);
  });

  it("installs an app, and says what is left to do", async () => {
    const { calls, transport } = api();
    const { container } = renderWithApi(card(), transport);
    fireEvent.click(await screen.findByRole("button", { name: "Install Ghost" }));
    const form = screen.getByRole("form", { name: "Install Ghost" });
    expect(within(form).queryByRole("status")).toBeNull();
    fireEvent.change(within(form).getByLabelText("Name"), { target: { value: "blog" } });
    fireEvent.change(within(form).getByLabelText("Domain"), { target: { value: "blog.example" } });
    fireEvent.click(within(form).getByLabelText("Also www., redirecting to the domain"));
    await expectAccessible(container);
    fireEvent.click(within(form).getByRole("button", { name: "Install Ghost" }));
    const done = await screen.findByRole("status");
    expect(calls[0]).toMatchObject({
      projectId: "a1",
      catalogAppId: "ghost",
      name: "blog",
      domain: "blog.example",
      addWww: true,
    });
    expect(done).toHaveTextContent("Ghost is being set up as blog");
    expect(done).toHaveTextContent("Make your account there now.");
    expect(within(done).getByRole("link", { name: "https://blog.example/ghost" })).toHaveAttribute(
      "href",
      "https://blog.example/ghost",
    );
    await expectAccessible(container);
  });

  it("installs without a domain, at the preview address", async () => {
    const { calls, transport } = api({ previewDomain: "ghost-alice.203-0-113-10.sslip.io" });
    renderWithApi(card(), transport);
    fireEvent.click(await screen.findByRole("button", { name: "Install Ghost" }));
    // www. of no domain is nothing.
    fireEvent.click(screen.getByLabelText("Also www., redirecting to the domain"));
    fireEvent.click(screen.getByRole("button", { name: "Install Ghost" }));
    await screen.findByRole("link", { name: "https://ghost-alice.203-0-113-10.sslip.io/ghost" });
    expect(calls[0]).toMatchObject({ name: "ghost", domain: "", addWww: false });
  });

  it("warns when there is too little memory or disk space", async () => {
    const { transport } = api({ freeDiskBytes: 500n * mib });
    renderWithApi(card({ memoryLimit: 256n * mib }), transport);
    fireEvent.click(await screen.findByRole("button", { name: "Install Ghost" }));
    const form = screen.getByRole("form", { name: "Install Ghost" });
    expect(form).toHaveTextContent("may use 256 MiB of memory");
    expect(form).toHaveTextContent("has 500 MiB of free disk space");
  });

  it("keeps the form when the app cannot be installed", async () => {
    const { transport } = api({ refuse: true });
    renderWithApi(card(), transport);
    fireEvent.click(await screen.findByRole("button", { name: "Install Ghost" }));
    fireEvent.change(screen.getByLabelText("Domain"), { target: { value: "blog.example" } });
    fireEvent.click(screen.getByRole("button", { name: "Install Ghost" }));
    expect(await screen.findByRole("alert")).toHaveTextContent(/domain is taken/i);
    expect(screen.getByLabelText("Domain")).toHaveValue("blog.example");
    fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
    await screen.findByRole("list", { name: "App catalogue" });
  });

  it("installs nothing for those who may only look", async () => {
    const { transport } = api();
    renderWithApi(card({ canManage: false }), transport);
    await screen.findByRole("list", { name: "App catalogue" });
    await waitFor(() => expect(screen.queryByRole("button")).toBeNull());
  });
});
