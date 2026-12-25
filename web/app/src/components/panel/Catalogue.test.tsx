// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  AuthService,
  CatalogAppSchema,
  CatalogService,
  DomainSchema,
  InstallationState,
  type InstallCatalogAppRequest,
  InstallCatalogAppResponseSchema,
  SiteInstallationSchema,
  SiteSchema,
  SiteService,
  SiteState,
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
  setup: { path: "/ghost", text: "Make your account there." },
});

const wordpress = create(CatalogAppSchema, {
  id: "wordpress",
  name: "WordPress",
  summary: "Websites, blogs and shops.",
  website: "https://wordpress.org",
  licence: "GPL-2.0-or-later",
  memoryBytes: 150n * mib,
  diskBytes: 150n * mib,
  wordpress: {
    languages: [
      { code: "de_DE", name: "Deutsch" },
      { code: "en_US", name: "English" },
      { code: "fr_FR", name: "Français" },
    ],
  },
});

const laravel = create(CatalogAppSchema, {
  id: "laravel",
  name: "Laravel",
  summary: "A new app on the PHP framework, for you to build on.",
  website: "https://laravel.com",
  licence: "MIT",
  memoryBytes: 150n * mib,
  diskBytes: 100n * mib,
  laravel: {
    queueWorkerCommand: "php artisan queue:work",
    schedulerCommand: "php artisan schedule:run",
  },
});

function api({
  freeDiskBytes = 9000n * mib,
  previewDomain = "",
  refuse = false,
  installation = {} as { appName?: string; state?: InstallationState; message?: string },
} = {}) {
  const calls: InstallCatalogAppRequest[] = [];
  // The site that an installation makes, closed to visitors at first.
  const site = create(SiteSchema, { id: "s1", state: SiteState.APPLYING, locked: true });
  const retried: string[] = [];
  const transport = createRouterTransport(({ service }) => {
    service(AuthService, {
      getCurrentUser: () => ({ user: { id: "u1", name: "Ada", email: "ada.l@example.com" } }),
    });
    service(SiteService, {
      listSites: () => ({ sites: site.name ? [{ ...site, state: SiteState.READY }] : [] }),
      setSiteLock: (req) => {
        site.locked = req.locked;
        return { site };
      },
    });
    service(CatalogService, {
      listCatalogApps: () => ({
        apps: [ghost, { ...ghost, id: "umami", name: "Umami" }, wordpress, laravel],
        freeDiskBytes,
      }),
      installCatalogApp: (req) => {
        calls.push(req);
        if (refuse) throw new ConnectError("the domain is taken", Code.AlreadyExists);
        site.name = req.name;
        site.id = "s1";
        site.installation =
          req.wordpress || (req.laravel && installation.state)
            ? create(SiteInstallationSchema, installation)
            : undefined;
        site.previewDomain = previewDomain;
        site.domains = req.domain
          ? [create(DomainSchema, { name: req.domain, primary: true })]
          : [];
        return create(InstallCatalogAppResponseSchema, {
          app: req.wordpress || req.laravel ? undefined : { id: "c1", name: req.name },
          site,
        });
      },
      retryInstallation: (req) => {
        retried.push(req.siteId);
        site.installation = undefined; // it works this time
        site.locked = false;
        return { site };
      },
    });
  });
  return { calls, retried, transport };
}

const card = (props: { canManage?: boolean; memoryLimit?: bigint } = {}) => (
  <CatalogueCard projectId="a1" memoryLimit={4096n * mib} canManage {...props} />
);

describe("CatalogueCard", () => {
  it("lists the apps with what they need", async () => {
    const { transport } = api();
    const { container } = renderWithApi(card(), transport);
    const list = await screen.findByRole("list", { name: "App catalogue" });
    expect(within(list).getAllByRole("listitem")).toHaveLength(4);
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
    const steps = within(screen.getByRole("list", { name: "" })).getAllByRole("listitem");
    expect(steps.map((s) => s.textContent)).toEqual([
      "Open it below: the page waits until the app has started.",
      "Make your account there.",
      "Then open it to everyone. Until you do, visitors see that it is being set up.",
    ]);
    // Once the server has the site, its owner can open it.
    await waitFor(() =>
      expect(screen.getByRole("button", { name: "Open and set up: blog" })).toBeEnabled(),
    );
    await expectAccessible(container);
    fireEvent.click(screen.getByRole("button", { name: "Open to everyone: blog" }));
    expect(await screen.findByRole("link", { name: "https://blog.example" })).toHaveAttribute(
      "href",
      "https://blog.example",
    );
    expect(screen.queryByRole("button", { name: "Open and set up: blog" })).toBeNull();
    await expectAccessible(container);
    fireEvent.click(screen.getByRole("button", { name: "Hide" }));
    expect(screen.queryByText(/is being set up as/)).toBeNull();
  });

  it("installs without a domain, at the preview address", async () => {
    const { calls, transport } = api({ previewDomain: "ghost-alice.203-0-113-10.sslip.io" });
    renderWithApi(card(), transport);
    fireEvent.click(await screen.findByRole("button", { name: "Install Ghost" }));
    // www. of no domain is nothing.
    fireEvent.click(screen.getByLabelText("Also www., redirecting to the domain"));
    fireEvent.click(screen.getByRole("button", { name: "Install Ghost" }));
    await screen.findByRole("button", { name: "Open and set up: ghost" });
    expect(calls[0]).toMatchObject({ name: "ghost", domain: "", addWww: false });
  });

  it("asks what WordPress needs, and shows how far its installation is", async () => {
    const { calls, retried, transport } = api({
      installation: {
        appName: "WordPress",
        state: InstallationState.FAILED,
        message: "it stopped (exit-code)\nError: no network",
      },
    });
    const { container } = renderWithApi(card(), transport);
    fireEvent.click(await screen.findByRole("button", { name: "Install WordPress" }));
    const form = screen.getByRole("form", { name: "Install WordPress" });
    // The one who installs it, in the browser's language.
    await waitFor(() =>
      expect(within(form).getByLabelText("Administrator's e-mail")).toHaveValue(
        "ada.l@example.com",
      ),
    );
    expect(within(form).getByLabelText("Administrator's user name")).toHaveValue("ada.l");
    expect(within(form).getByLabelText("Language")).toHaveValue("en_US");
    const enter = (label: string, value: string) =>
      fireEvent.change(within(form).getByLabelText(label), { target: { value } });
    enter("Name", "blog");
    enter("Domain", "blog.example");
    enter("Title", " Ada's blog ");
    enter("Language", "fr_FR");
    enter("Administrator's user name", "ada");
    await expectAccessible(container);
    fireEvent.click(within(form).getByRole("button", { name: "Install WordPress" }));
    expect(await screen.findByText(/^WordPress could not be installed\. It stopped/)).toBeVisible();
    expect(calls[0]).toMatchObject({
      catalogAppId: "wordpress",
      name: "blog",
      domain: "blog.example",
      wordpress: {
        title: "Ada's blog",
        language: "fr_FR",
        adminUser: "ada",
        adminEmail: "ada.l@example.com",
      },
    });
    expect(screen.getByText("Error: no network")).toBeInTheDocument();
    // Nothing to open or to set up by hand.
    expect(screen.queryByRole("button", { name: /^Open/ })).toBeNull();
    await expectAccessible(container);
    fireEvent.click(screen.getByRole("button", { name: "Try again: blog" }));
    expect(await screen.findByRole("link", { name: "https://blog.example" })).toBeInTheDocument();
    expect(retried).toEqual(["s1"]);
    await expectAccessible(container);
  });

  it("offers Laravel's worker and scheduler, and says where its code is", async () => {
    const { calls, transport } = api();
    const { container } = renderWithApi(card(), transport);
    fireEvent.click(await screen.findByRole("button", { name: "Install Laravel" }));
    const form = within(screen.getByRole("form", { name: "Install Laravel" }));
    expect(form.getByRole("checkbox", { name: "A queue worker" })).toBeChecked();
    form.getByText(/php artisan queue:work/);
    fireEvent.click(form.getByRole("checkbox", { name: "The scheduler, every minute" }));
    fireEvent.change(form.getByLabelText("Name"), { target: { value: "shop" } });
    fireEvent.change(form.getByLabelText("Domain"), { target: { value: "shop.example" } });
    await expectAccessible(container);
    fireEvent.click(form.getByRole("button", { name: "Install Laravel" }));
    expect(await screen.findByRole("link", { name: "https://shop.example" })).toBeInTheDocument();
    expect(calls[0]).toMatchObject({
      catalogAppId: "laravel",
      laravel: { queueWorker: true, scheduler: false },
    });
    expect(calls[0]?.wordpress).toBeUndefined();
    expect(screen.getByText("~/sites/shop")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /^Open/ })).toBeNull();
  });

  it("asks for a domain when the site has no address", async () => {
    const { transport } = api();
    renderWithApi(card(), transport);
    fireEvent.click(await screen.findByRole("button", { name: "Install Umami" }));
    fireEvent.click(screen.getByRole("button", { name: "Install Umami" }));
    expect(await screen.findByText(/Add a domain to its site/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /^Open/ })).toBeNull();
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
