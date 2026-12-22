// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { type CatalogApp, CatalogService, type InstallCatalogAppResponse } from "@innkeeper/api";
import { Button, Card, Checkbox, Field, Notice } from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { type FormEvent, useId, useState } from "react";
import { describeNeeds, shortages, siteAddress } from "../../lib/catalogue.ts";
import { errorMessage } from "../../lib/errors.ts";

/**
 * The app catalogue (ADR-0027): apps that Innkeeper sets up in a project,
 * with a site and passwords of their own.
 */
export function CatalogueCard({
  projectId,
  memoryLimit,
  canManage,
}: {
  projectId: string;
  /** What the project may use; 0 if it is not known. */
  memoryLimit: bigint;
  canManage: boolean;
}) {
  const { data, error, isPending } = useQuery(
    CatalogService.method.listCatalogApps,
    { projectId },
    { staleTime: 60_000, refetchOnWindowFocus: false },
  );
  const [choice, setChoice] = useState<CatalogApp>();
  const [done, setDone] = useState<{ app: CatalogApp; made: InstallCatalogAppResponse }>();
  return (
    <Card title="App catalogue">
      <div className="flex flex-col gap-4">
        <p className="text-sm text-fg-muted">
          Innkeeper sets these apps up for you, with HTTPS and passwords of their own. You find them
          afterwards under Sites and apps and under Container apps.
        </p>
        {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
        {isPending && <p className="text-fg-muted">Loading…</p>}
        {done && <Installed {...done} onClose={() => setDone(undefined)} />}
        {choice ? (
          <InstallForm
            key={choice.id}
            projectId={projectId}
            app={choice}
            warnings={shortages(choice, memoryLimit, data?.freeDiskBytes ?? 0n)}
            onClose={() => setChoice(undefined)}
            onDone={(made) => {
              setDone({ app: choice, made });
              setChoice(undefined);
            }}
          />
        ) : (
          data && (
            <ul aria-label="App catalogue" className="grid gap-3 sm:grid-cols-2">
              {data.apps.map((a) => (
                <CatalogueItem
                  key={a.id}
                  app={a}
                  onInstall={
                    canManage
                      ? () => {
                          setDone(undefined);
                          setChoice(a);
                        }
                      : undefined
                  }
                />
              ))}
            </ul>
          )
        )}
      </div>
    </Card>
  );
}

function CatalogueItem({ app, onInstall }: { app: CatalogApp; onInstall?: () => void }) {
  return (
    <li className="flex flex-col gap-2 rounded-lg border border-line p-3 text-sm">
      <h3 className="text-base font-medium">{app.name}</h3>
      <p>{app.summary}</p>
      <p className="text-xs text-fg-muted">
        {describeNeeds(app)}.{" "}
        <a
          href={app.website}
          target="_blank"
          rel="noreferrer"
          className="underline underline-offset-4"
        >
          {app.name}'s website
        </a>
        , {app.licence} licence.
      </p>
      {onInstall && (
        <div className="mt-auto pt-1">
          <Button onClick={onInstall} aria-label={`Install ${app.name}`}>
            Install
          </Button>
        </div>
      )}
    </li>
  );
}

function InstallForm({
  projectId,
  app,
  warnings,
  onClose,
  onDone,
}: {
  projectId: string;
  app: CatalogApp;
  warnings: string[];
  onClose: () => void;
  onDone: (made: InstallCatalogAppResponse) => void;
}) {
  const transport = useTransport();
  const queryClient = useQueryClient();
  const titleId = useId();
  const [name, setName] = useState(app.id);
  const [domain, setDomain] = useState("");
  const [www, setWww] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();

  async function install(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError(undefined);
    try {
      const made = await createClient(CatalogService, transport).installCatalogApp({
        projectId,
        catalogAppId: app.id,
        name: name.trim(),
        domain: domain.trim(),
        addWww: www && domain.trim() !== "",
      });
      // The cards of sites and container apps have one more.
      void queryClient.invalidateQueries();
      onDone(made);
    } catch (err) {
      setError(errorMessage(err));
      setBusy(false);
    }
  }

  return (
    <form
      aria-labelledby={titleId}
      onSubmit={(e) => void install(e)}
      noValidate
      className="flex flex-col gap-4 rounded-lg border border-line p-4"
    >
      <h3 id={titleId} className="font-medium">
        Install {app.name}
      </h3>
      {warnings.map((w) => (
        <Notice key={w} tone="warning">
          {w}
        </Notice>
      ))}
      <div className="grid gap-4 sm:grid-cols-2">
        <Field
          label="Name"
          value={name}
          onChange={(e) => setName(e.target.value)}
          hint="Of the app and its site: 3 to 32 lowercase letters, digits and hyphens."
          autoComplete="off"
          autoCapitalize="none"
          spellCheck={false}
        />
        <Field
          label="Domain"
          value={domain}
          onChange={(e) => setDomain(e.target.value)}
          placeholder="blog.example.com"
          hint="Leave it empty to try the app at a preview address first."
          autoComplete="off"
          autoCapitalize="none"
          spellCheck={false}
        />
      </div>
      <Checkbox
        label="Also www., redirecting to the domain"
        checked={www}
        onChange={(e) => setWww(e.target.checked)}
      />
      {error && <Notice tone="danger">{error}</Notice>}
      <div className="flex flex-wrap justify-end gap-2">
        <Button onClick={onClose} disabled={busy}>
          Cancel
        </Button>
        <Button type="submit" variant="primary" busy={busy}>
          Install {app.name}
        </Button>
      </div>
    </form>
  );
}

/** What an installation made, and what is left to do. */
function Installed({
  app,
  made,
  onClose,
}: {
  app: CatalogApp;
  made: InstallCatalogAppResponse;
  onClose: () => void;
}) {
  const address = siteAddress(made.site);
  return (
    <Notice tone="success">
      <div className="flex flex-col items-start gap-2">
        <p>
          {app.name} is being set up as <strong>{made.app?.name}</strong>. The server downloads it
          first, which can take a few minutes: Container apps shows when it runs.
        </p>
        <p>
          {address ? (
            <>
              Then open{" "}
              <a
                href={address + (app.setup?.path ?? "/")}
                target="_blank"
                rel="noreferrer"
                className="break-all underline underline-offset-4"
              >
                {address + (app.setup?.path ?? "/")}
              </a>
              .{" "}
            </>
          ) : (
            "Add a domain to its site to open it. "
          )}
          {app.setup?.text}
        </p>
        <Button onClick={onClose}>Close</Button>
      </div>
    </Notice>
  );
}
