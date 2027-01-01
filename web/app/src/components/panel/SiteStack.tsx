// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import {
  ContainerAppService,
  type PhpVersion,
  ProcessService,
  type Site,
  SiteKind,
  SiteService,
} from "@innkeeper/api";
import { Button, Checkbox, Field, Notice, SegmentedControl, SelectField } from "@innkeeper/ui";
import { type FormEvent, useState } from "react";
import { type Backend, type BackendRef, backendsOf, siteBackendKey } from "../../lib/backends.ts";
import {
  checkPhpSettings,
  phpLimits,
  phpVersionLabel,
  phpVersionWarning,
} from "../../lib/sites.ts";

/** What a site runs, as the forms choose it. */
export type KindChoice = "static" | "php" | "app";

export function kindChoice(kind: SiteKind): KindChoice {
  if (kind === SiteKind.PHP) return "php";
  return kind === SiteKind.APP ? "app" : "static";
}

export function siteKind(choice: KindChoice): SiteKind {
  if (choice === "php") return SiteKind.PHP;
  return choice === "app" ? SiteKind.APP : SiteKind.STATIC;
}

/** The project's apps that sites can send requests to; none until all are known. */
export function useBackends(projectId: string): Backend[] {
  const processes = useQuery(ProcessService.method.listProcesses, { projectId });
  const containers = useQuery(ContainerAppService.method.listContainerApps, { projectId });
  if (processes.isPending || containers.isPending) return [];
  return backendsOf(processes.data?.processes ?? [], containers.data?.apps ?? []);
}

/** The app chosen in a form: the first until one is, as the apps may load after it. */
export function chosenBackend(apps: Backend[], key: string): Backend | undefined {
  return key ? apps.find((a) => a.key === key) : apps[0];
}

/** An app of the project, to serve a site or a path of it. */
export function AppSelect({
  label = "App",
  apps,
  value,
  onChange,
}: {
  label?: string;
  apps: Backend[];
  value: string;
  onChange: (value: string) => void;
}) {
  const groups = [
    { label: "Web apps", apps: apps.filter((a) => a.kind === "web") },
    { label: "Container apps", apps: apps.filter((a) => a.kind === "container") },
  ].filter((g) => g.apps.length > 0);
  return (
    <SelectField label={label} value={value} onChange={(e) => onChange(e.target.value)}>
      {groups.map((g) => (
        <optgroup key={g.label} label={g.label}>
          {g.apps.map((a) => (
            <option key={a.key} value={a.key}>
              {a.label}
            </option>
          ))}
        </optgroup>
      ))}
    </SelectField>
  );
}

/** The PHP versions that sites can use, newest first. */
export function usePhpVersions(): PhpVersion[] {
  const { data } = useQuery(SiteService.method.listPhpVersions, {});
  return data?.versions ?? [];
}

/** The version new PHP sites get. */
export function defaultPhpVersion(versions: PhpVersion[]): string {
  return versions.find((v) => v.isDefault)?.version ?? "";
}

/** Static files, PHP, or one of the project's apps when it has one. */
export function KindControl({
  name,
  value,
  onChange,
  withApps = false,
}: {
  name: string;
  value: KindChoice;
  onChange: (value: KindChoice) => void;
  withApps?: boolean;
}) {
  const options: { value: KindChoice; label: string }[] = [
    { value: "static", label: "Static files" },
    { value: "php", label: "PHP" },
  ];
  if (withApps || value === "app") options.push({ value: "app", label: "An app" });
  return (
    <SegmentedControl
      legend="Runs"
      name={name}
      options={options}
      value={value}
      onChange={onChange}
    />
  );
}

/** The PHP version, with a warning for one the PHP project no longer fixes. */
export function PhpVersionSelect({
  versions,
  value,
  onChange,
  none,
}: {
  versions: PhpVersion[];
  value: string;
  onChange: (value: string) => void;
  /** What it is called to have no PHP at all, where that can be chosen. */
  none?: string;
}) {
  const warning = phpVersionWarning(versions.find((v) => v.version === value));
  return (
    <div className="flex flex-col gap-2">
      <SelectField label="PHP version" value={value} onChange={(e) => onChange(e.target.value)}>
        {versions.map((v) => (
          <option key={v.version} value={v.version}>
            {phpVersionLabel(v)}
          </option>
        ))}
        {none && <option value="">{none}</option>}
      </SelectField>
      {warning && <Notice tone="warning">{warning}</Notice>}
    </div>
  );
}

/** What a site runs from now on. */
export interface SiteStack {
  kind: SiteKind;
  phpVersion: string;
  /** For an App site, its web app or its container app. */
  appProcessId?: string;
  appContainer?: BackendRef["container"];
  phpSettings?: {
    memoryLimitMib: number;
    uploadMaxMib: number;
    maxExecutionSeconds: number;
    displayErrors: boolean;
  };
  /** Its folder in the project's home; "" for the usual one, undefined to keep it. */
  folder?: string;
}

/**
 * Changes what a site runs: static files or PHP, and for PHP its version
 * and the php.ini settings the panel offers (ADR-0021).
 */
/** Where the files of a site are that has no folder of its own. */
export const usualFolder = (name: string) => `sites/${name}/public`;

export function SiteStackForm({
  site,
  versions,
  apps,
  busy,
  onSave,
  onCancel,
}: {
  site: Site;
  versions: PhpVersion[];
  apps: Backend[];
  busy: boolean;
  onSave: (stack: SiteStack) => Promise<void>;
  onCancel: () => void;
}) {
  const settings = site.phpSettings;
  const [kind, setKind] = useState<KindChoice>(kindChoice(site.kind));
  const [chosenApp, setApp] = useState(siteBackendKey(site));
  const app = chosenBackend(apps, chosenApp);
  const [version, setVersion] = useState(site.phpVersion || defaultPhpVersion(versions));
  const [memory, setMemory] = useState(String(settings?.memoryLimitMib ?? 256));
  const [upload, setUpload] = useState(String(settings?.uploadMaxMib ?? 64));
  const [seconds, setSeconds] = useState(String(settings?.maxExecutionSeconds ?? 60));
  const [displayErrors, setDisplayErrors] = useState(settings?.displayErrors ?? false);
  const [folder, setFolder] = useState(site.folder || usualFolder(site.name));
  const [error, setError] = useState<string>();

  async function submit(event: FormEvent) {
    event.preventDefault();
    const wanted = folder.trim() === usualFolder(site.name) ? "" : folder.trim();
    const files = wanted === site.folder ? {} : { folder: wanted };
    if (kind === "static") {
      await onSave({ kind: SiteKind.STATIC, phpVersion: "", ...files });
      return;
    }
    if (kind === "app") {
      // Without a choice, a site that has an app keeps it.
      if (!app && site.kind !== SiteKind.APP) {
        setError("Add a web app or a container app to the project first.");
        return;
      }
      setError(undefined);
      await onSave({
        kind: SiteKind.APP,
        phpVersion: "",
        appProcessId: app?.ref.processId,
        appContainer: app?.ref.container,
      });
      return;
    }
    const phpSettings = {
      memoryLimitMib: Number(memory),
      uploadMaxMib: Number(upload),
      maxExecutionSeconds: Number(seconds),
      displayErrors,
    };
    const problem = checkPhpSettings(phpSettings);
    if (problem) {
      setError(problem);
      return;
    }
    setError(undefined);
    await onSave({ kind: SiteKind.PHP, phpVersion: version, phpSettings, ...files });
  }

  const { memoryLimitMib: m, uploadMaxMib: u, maxExecutionSeconds: t } = phpLimits;
  return (
    <form
      onSubmit={submit}
      noValidate
      aria-label={`What ${site.name} runs`}
      className="flex flex-col gap-3 rounded-lg border border-line p-4"
    >
      <KindControl
        name={`kind-${site.id}`}
        value={kind}
        onChange={setKind}
        withApps={apps.length > 0}
      />
      {kind === "app" &&
        (apps.length > 0 ? (
          <AppSelect apps={apps} value={app?.key ?? ""} onChange={setApp} />
        ) : (
          <Notice tone="warning">
            The project has no app left that listens on a port: add one, or choose another kind.
          </Notice>
        ))}
      {kind === "php" && (
        <>
          <PhpVersionSelect versions={versions} value={version} onChange={setVersion} />
          <div className="grid gap-3 sm:grid-cols-3">
            <Field
              label="Memory limit (MiB)"
              type="number"
              inputMode="numeric"
              min={m.min}
              max={m.max}
              value={memory}
              onChange={(e) => setMemory(e.target.value)}
            />
            <Field
              label="Upload size (MiB)"
              type="number"
              inputMode="numeric"
              min={u.min}
              max={u.max}
              value={upload}
              onChange={(e) => setUpload(e.target.value)}
            />
            <Field
              label="Execution time (seconds)"
              type="number"
              inputMode="numeric"
              min={t.min}
              max={t.max}
              value={seconds}
              onChange={(e) => setSeconds(e.target.value)}
            />
          </div>
          <Checkbox
            label="Show errors in pages"
            hint="For development only: visitors would see paths and code."
            checked={displayErrors}
            onChange={(e) => setDisplayErrors(e.target.checked)}
          />
          <p className="text-xs text-fg-muted">
            Other settings go in a <span className="font-mono">.user.ini</span> file in the site's
            files, which PHP reads as usual.
          </p>
        </>
      )}
      {kind !== "app" && (
        <Field
          label="Folder"
          hint="With the site's files, from the project's home. Another folder shows other files: none are moved."
          value={folder}
          onChange={(e) => setFolder(e.target.value)}
          autoComplete="off"
          autoCapitalize="none"
          spellCheck={false}
          maxLength={200}
        />
      )}
      {kind === "app" && site.kind !== SiteKind.APP && (
        <Notice tone="info">
          The app answers every request of the site's domains: its files are no longer served, but
          stay in the project's home.
        </Notice>
      )}
      {kind === "static" && site.kind === SiteKind.PHP && (
        <Notice tone="info">
          As static files, PHP files are neither run nor served. The PHP version and settings are
          kept for when the site runs PHP again.
        </Notice>
      )}
      {error && <Notice tone="danger">{error}</Notice>}
      <div className="flex gap-2">
        <Button type="submit" variant="primary" busy={busy}>
          Save
        </Button>
        <Button type="button" onClick={onCancel} disabled={busy}>
          Cancel
        </Button>
      </div>
    </form>
  );
}
