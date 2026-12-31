// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { type PhpVersion, SiteService } from "@innkeeper/api";
import { Button, Checkbox, Field } from "@innkeeper/ui";
import { Plus } from "lucide-react";
import { useState } from "react";
import { useAsked } from "../../lib/asked.ts";
import type { Backend } from "../../lib/backends.ts";
import { checkSiteName } from "../../lib/sites.ts";
import { DomainRefused } from "./DomainRefused.tsx";
import {
  AppSelect,
  chosenBackend,
  defaultPhpVersion,
  type KindChoice,
  KindControl,
  PhpVersionSelect,
  siteKind,
  usualFolder,
} from "./SiteStack.tsx";

/** A form that creates a site, with its first domain if given. */
export function NewSite({
  projectId,
  versions,
  apps,
  onCreated,
}: {
  projectId: string;
  versions: PhpVersion[];
  apps: Backend[];
  onCreated: () => Promise<unknown>;
}) {
  const transport = useTransport();
  const [name, setName] = useState("");
  const [domain, setDomain] = useState("");
  const [www, setWww] = useState(true);
  const [kind, setKind] = useState<KindChoice>("static");
  const [chosenVersion, setVersion] = useState("");
  const version = chosenVersion || defaultPhpVersion(versions);
  const [chosenApp, setApp] = useState("");
  const app = chosenBackend(apps, chosenApp);
  const [folder, setFolder] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>();
  useAsked("site", ({ fill = "" }) => (fill.includes(".") ? setDomain(fill) : setName(fill)));

  async function create(besideOthers: boolean) {
    const wanted = name.trim();
    const nameError = checkSiteName(wanted);
    if (nameError) {
      setError(new Error(nameError));
      return;
    }
    setBusy(true);
    setError(undefined);
    try {
      await createClient(SiteService, transport).createSite({
        projectId,
        name: wanted,
        domain: domain.trim(),
        addWww: domain.trim() !== "" && www,
        kind: siteKind(kind),
        phpVersion: kind === "php" ? version : "",
        appProcessId: kind === "app" ? app?.ref.processId : undefined,
        appContainer: kind === "app" ? app?.ref.container : undefined,
        folder: kind === "app" ? "" : folder.trim(),
        besideOthers,
      });
      setName("");
      setDomain("");
      setFolder("");
      await onCreated();
    } catch (e) {
      setError(e);
    } finally {
      setBusy(false);
    }
  }

  return (
    <form
      onSubmit={(event) => {
        event.preventDefault();
        void create(false);
      }}
      noValidate
      aria-label="New site"
      className="flex flex-col gap-3"
    >
      <div className="grid gap-3 sm:grid-cols-2">
        <Field
          label="Site name"
          hint="3 to 32 lowercase letters, digits and hyphens."
          value={name}
          onChange={(e) => setName(e.target.value)}
          autoComplete="off"
          autoCapitalize="none"
          spellCheck={false}
          maxLength={32}
        />
        <Field
          label="Domain"
          hint="Optional: you can add domains later."
          value={domain}
          onChange={(e) => setDomain(e.target.value)}
          placeholder="example.com"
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
      <KindControl
        name={`new-site-kind-${projectId}`}
        value={kind}
        onChange={setKind}
        withApps={apps.length > 0}
      />
      {kind === "php" && (
        <PhpVersionSelect versions={versions} value={version} onChange={setVersion} />
      )}
      {kind === "app" && <AppSelect apps={apps} value={app?.key ?? ""} onChange={setApp} />}
      {kind !== "app" && (
        <Field
          label="Folder"
          hint="Optional: where its files are in the project's home, such as public_html."
          value={folder}
          onChange={(e) => setFolder(e.target.value)}
          placeholder={usualFolder(name.trim() || "name")}
          autoComplete="off"
          autoCapitalize="none"
          spellCheck={false}
          maxLength={200}
        />
      )}
      <DomainRefused error={error} busy={busy} onAllow={() => void create(true)} />
      <div>
        <Button type="submit" variant="primary" busy={busy}>
          {!busy && <Plus aria-hidden size={16} />}
          Create site
        </Button>
      </div>
    </form>
  );
}
