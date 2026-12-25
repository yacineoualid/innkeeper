// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  type CatalogApp,
  CatalogService,
  type InstallCatalogAppResponse,
  SiteService,
} from "@innkeeper/api";
import { Button, Card, Checkbox, Field, Notice, SelectField } from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { type FormEvent, useId, useState } from "react";
import {
  describeNeeds,
  shortages,
  siteAddress,
  suggestLanguage,
  suggestUserName,
} from "../../lib/catalogue.ts";
import { errorMessage } from "../../lib/errors.ts";
import { useCurrentUser } from "../../lib/session.ts";
import { siteRefreshInterval } from "../../lib/sites.ts";
import { ClosedSiteActions } from "./ClosedSite.tsx";
import { InstallationProgress } from "./InstallationProgress.tsx";
import { SectionLink } from "./ProjectNav.tsx";

/**
 * The app catalogue (ADR-0027): apps that Innkeeper sets up in a project,
 * with a site and passwords of their own.
 */
export function CatalogueCard({
  projectId,
  memoryLimit,
  diskLeft,
  canManage,
}: {
  projectId: string;
  /** What the project may use; 0 if it is not known. */
  memoryLimit: bigint;
  /** What its limit on disk space leaves; undefined without one that holds. */
  diskLeft?: bigint;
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
          Innkeeper sets these apps up for you, with HTTPS and passwords of their own. Each gets a
          site, under{" "}
          <SectionLink projectId={projectId} section="sites">
            Sites
          </SectionLink>
          . Those that run in containers are among the container apps too.
        </p>
        {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
        {isPending && <p className="text-fg-muted">Loading…</p>}
        {done && <Installed {...done} projectId={projectId} onClose={() => setDone(undefined)} />}
        {choice ? (
          <InstallForm
            key={choice.id}
            projectId={projectId}
            app={choice}
            warnings={shortages(choice, memoryLimit, data?.freeDiskBytes ?? 0n, diskLeft)}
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
  const languages = app.wordpress?.languages ?? [];
  const [title, setTitle] = useState("");
  const [language, setLanguage] = useState(() => suggestLanguage(languages, navigator.language));
  // The one who installs it, unless they enter someone else.
  const me = useCurrentUser().data?.user;
  const [enteredUser, setAdminUser] = useState<string>();
  const [enteredEmail, setAdminEmail] = useState<string>();
  const adminEmail = enteredEmail ?? me?.email ?? "";
  const adminUser = enteredUser ?? suggestUserName(me?.email ?? "");
  const [queueWorker, setQueueWorker] = useState(true);
  const [scheduler, setScheduler] = useState(true);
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
        wordpress: app.wordpress && {
          title: title.trim(),
          language,
          adminUser: adminUser.trim(),
          adminEmail: adminEmail.trim(),
        },
        laravel: app.laravel && { queueWorker, scheduler },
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
          hint={
            app.wordpress
              ? "WordPress keeps the address that it is installed at. Leave it empty to try it first, at a preview address."
              : "Leave it empty to try the app at a preview address first."
          }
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
      {app.wordpress && (
        <div className="grid gap-4 sm:grid-cols-2">
          <Field
            label="Title"
            value={title}
            onChange={(e) => setTitle(e.target.value)}
            hint="Of the website. It can be changed later."
            autoComplete="off"
          />
          <SelectField
            label="Language"
            value={language}
            onChange={(e) => setLanguage(e.target.value)}
          >
            {languages.map((l) => (
              <option key={l.code} value={l.code}>
                {l.name}
              </option>
            ))}
          </SelectField>
          <Field
            label="Administrator's user name"
            value={adminUser}
            onChange={(e) => setAdminUser(e.target.value)}
            hint="In WordPress. Not admin, which attackers try first."
            autoComplete="off"
            autoCapitalize="none"
            spellCheck={false}
          />
          <Field
            label="Administrator's e-mail"
            type="email"
            value={adminEmail}
            onChange={(e) => setAdminEmail(e.target.value)}
            hint="WordPress writes to it about updates and problems."
            autoComplete="off"
          />
        </div>
      )}
      {app.laravel && (
        <fieldset className="flex flex-col gap-3">
          <legend className="mb-2 text-sm font-medium">
            Also run, as processes of the project
          </legend>
          <Checkbox
            label="A queue worker"
            hint={`For jobs that the app puts aside, such as sending mail: ${app.laravel.queueWorkerCommand}`}
            checked={queueWorker}
            onChange={(e) => setQueueWorker(e.target.checked)}
          />
          <Checkbox
            label="The scheduler, every minute"
            hint={`For tasks at set times: ${app.laravel.schedulerCommand}`}
            checked={scheduler}
            onChange={(e) => setScheduler(e.target.checked)}
          />
        </fieldset>
      )}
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
  projectId,
  onClose,
}: {
  app: CatalogApp;
  made: InstallCatalogAppResponse;
  projectId: string;
  onClose: () => void;
}) {
  // As the card of sites asks for them: the site as it is by now.
  const { data, refetch } = useQuery(
    SiteService.method.listSites,
    { projectId },
    { refetchInterval: (query) => siteRefreshInterval(query.state.data?.sites ?? []) },
  );
  const site = data?.sites.find((s) => s.id === made.site?.id) ?? made.site;
  const address = siteAddress(site);
  if ((app.wordpress || app.laravel) && site) {
    return (
      <div className="flex flex-col gap-3">
        <InstallationProgress site={site} canManage onChange={refetch} />
        {!site.installation && (
          <Notice tone="success">
            {app.name} is installed, at{" "}
            <a
              href={address}
              target="_blank"
              rel="noreferrer"
              className="break-all underline underline-offset-4"
            >
              {address}
            </a>
            .
            {app.laravel && (
              <>
                {" "}
                Its code is in <span className="font-mono text-xs">~/sites/{site.name}</span>:
                change it under Files, over SFTP or in the terminal.
              </>
            )}
          </Notice>
        )}
        <div>
          <Button onClick={onClose}>Hide</Button>
        </div>
      </div>
    );
  }
  return (
    <div className="flex flex-col gap-3">
      <Notice tone="success">
        {app.name} is being set up as <strong>{made.app?.name}</strong>. The server downloads it
        first, which can take a few minutes.
      </Notice>
      {site?.locked ? (
        <ol className="flex list-decimal flex-col gap-1 ps-5 text-sm">
          <li>
            {address ? (
              "Open it below: the page waits until the app has started."
            ) : (
              <>
                Add a domain to its site, under{" "}
                <SectionLink projectId={projectId} section="sites">
                  Sites
                </SectionLink>
                , to have an address to open.
              </>
            )}
          </li>
          <li>{app.setup?.text}</li>
          <li>Then open it to everyone. Until you do, visitors see that it is being set up.</li>
        </ol>
      ) : (
        address && (
          <p className="text-sm">
            It is open to everyone, at{" "}
            <a
              href={address}
              target="_blank"
              rel="noreferrer"
              className="break-all underline underline-offset-4"
            >
              {address}
            </a>
            .
          </p>
        )
      )}
      {site?.locked && address && (
        <ClosedSiteActions site={site} label="Open and set up" onChange={refetch} />
      )}
      <div>
        {/* Not "Close", which here could mean the site. */}
        <Button onClick={onClose}>Hide</Button>
      </div>
    </div>
  );
}
