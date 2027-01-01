// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  type CheckComposeFileResponse,
  type ComposeVariable,
  type ContainerApp,
  ContainerAppService,
  type EnvironmentVariable,
} from "@innkeeper/api";
import { Button, Checkbox, Dialog, DialogClose, Field, Notice, PrimaryButton } from "@innkeeper/ui";
import {
  type FormEvent,
  lazy,
  type RefObject,
  Suspense,
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
} from "react";
import {
  looksSecret,
  refusedFindings,
  type VariableDraft,
  variableChanges,
} from "../../lib/containers.ts";
import { useDebounced } from "../../lib/debounce.ts";
import { errorMessage } from "../../lib/errors.ts";
import { checkProcessName } from "../../lib/processes.ts";
import type { CodeEditorHandle } from "./CodeEditor.tsx";
import { Findings, NoEffect, Services } from "./ContainerServices.tsx";

const CodeEditor = lazy(() => import("./CodeEditor.tsx").then((m) => ({ default: m.CodeEditor })));

/**
 * Creates a container app, or changes one's file and variables. The control
 * plane reads the file as it is typed, and says what it makes of it before
 * anything is saved.
 */
export function ContainerAppForm({
  projectId,
  app,
  leave,
  onClose,
  onDone,
}: {
  projectId: string;
  app?: ContainerApp;
  /** What closes it for whoever shows it: it asks first if something would be lost. */
  leave?: RefObject<(() => void) | undefined>;
  onClose: () => void;
  onDone: () => Promise<unknown>;
}) {
  const transport = useTransport();
  const [name, setName] = useState(app?.name ?? "");
  const [nameError, setNameError] = useState<string>();
  // The editor keeps the text; file follows it.
  const handle = useRef<CodeEditorHandle>(null);
  const initial = useRef(app?.file ?? "").current;
  const [file, setFile] = useState(initial);
  const [drafts, setDrafts] = useState<Record<string, VariableDraft>>({});
  const [removed, setRemoved] = useState<string[]>([]);
  const [error, setError] = useState<string>();
  const [busy, setBusy] = useState(false);
  const [confirmClose, setConfirmClose] = useState(false);
  const saved = app?.variables ?? noVariables;

  const changes = useMemo(() => variableChanges(saved, drafts, removed), [saved, drafts, removed]);
  const request = useMemo(
    () => ({
      projectId,
      appId: app?.id ?? "",
      file,
      // The check needs no secret's value, so none is sent for it.
      setVariables: changes.setVariables.map((v) => (v.secret ? { ...v, value: "" } : v)),
      removeVariables: changes.removeVariables,
    }),
    [projectId, app?.id, file, changes],
  );
  const settled = useDebounced(request, 400);
  const check = useQuery(ContainerAppService.method.checkComposeFile, settled, {
    enabled: settled.file.trim() !== "",
    retry: false,
    gcTime: 0,
    refetchOnWindowFocus: false,
    placeholderData: (previous?: CheckComposeFileResponse) => previous,
  });
  const reading = file.trim() !== "" && (settled !== request || check.isFetching);
  const result = file.trim() === "" ? undefined : check.data;

  const onChange = useCallback(() => setFile(handle.current?.text() ?? ""), []);
  const dirty =
    file !== initial ||
    (!app && name !== "") ||
    changes.setVariables.length + changes.removeVariables.length > 0;

  const cancel = () => (dirty ? setConfirmClose(true) : onClose());
  useEffect(() => {
    if (leave) leave.current = cancel;
  });
  useEffect(
    () => () => {
      if (leave) leave.current = undefined;
    },
    [leave],
  );

  async function save() {
    const found = app ? undefined : checkProcessName(name);
    setNameError(found);
    setError(undefined);
    if (found) return;
    setBusy(true);
    try {
      const client = createClient(ContainerAppService, transport);
      const text = handle.current?.text() ?? file;
      if (app) await client.updateContainerApp({ id: app.id, file: text, ...changes });
      else
        await client.createContainerApp({
          projectId,
          name,
          file: text,
          setVariables: changes.setVariables,
        });
      await onDone();
    } catch (e) {
      setError(errorMessage(e));
      setBusy(false);
    }
  }

  return (
    <form
      aria-label={app ? `Change ${app.name}` : "New container app"}
      onSubmit={(e: FormEvent) => {
        e.preventDefault();
        void save();
      }}
      noValidate
      className="flex flex-col gap-4"
    >
      {!app && (
        <Field
          label="Name"
          value={name}
          onChange={(e) => setName(e.target.value)}
          error={nameError}
          hint="Such as blog: 2 to 32 lowercase letters, digits and hyphens."
          autoComplete="off"
          spellCheck={false}
        />
      )}
      <div className="flex flex-col gap-1.5">
        <p className="text-sm font-medium">Compose file</p>
        <Suspense fallback={<p className="text-fg-muted">Loading the editor…</p>}>
          <CodeEditor
            initial={initial}
            lineSeparator={"\n"}
            language="yaml"
            label="Compose file"
            onChange={onChange}
            onSave={() => void save()}
            handle={handle}
            className="h-80"
          />
        </Suspense>
        <p className="text-xs text-fg-muted">
          Paste the app's docker-compose.yml or compose.yaml. It uses ready-made images; write{" "}
          <span className="font-mono">{`\${NAME}`}</span> for values that you give below, such as
          passwords.
        </p>
      </div>
      <p role="status" className="sr-only">
        {reading ? "" : result ? summary(result) : ""}
      </p>
      {check.error && file.trim() !== "" && (
        <Notice tone="danger">{errorMessage(check.error)}</Notice>
      )}
      {result && (
        <Reading
          app={app?.name ?? name}
          result={result}
          stale={reading}
          saved={saved}
          drafts={drafts}
          removed={removed}
          onDraft={(variable, draft) => setDrafts((d) => ({ ...d, [variable]: draft }))}
          onRemove={(variable) => setRemoved((r) => [...r, variable])}
        />
      )}
      {error && <Notice tone="danger">{error}</Notice>}
      <div className="flex flex-row-reverse flex-wrap justify-end gap-2">
        <Button disabled={busy} size="md" onClick={cancel}>
          Cancel
        </Button>
        <PrimaryButton busy={busy}>{app ? "Save" : "Add it"}</PrimaryButton>
      </div>
      <Dialog
        title="Discard your changes?"
        description="The Compose file and its variables are not saved."
        open={confirmClose}
        onOpenChange={setConfirmClose}
        footer={
          <>
            <DialogClose asChild>
              <Button>Keep editing</Button>
            </DialogClose>
            <Button variant="danger" onClick={onClose}>
              Discard changes
            </Button>
          </>
        }
      />
    </form>
  );
}

const noVariables: EnvironmentVariable[] = [];

/** What was read, in a sentence for a screen reader. */
function summary(r: CheckComposeFileResponse): string {
  const refused = refusedFindings(r.findings).length;
  if (refused === 1) return "One thing in the file must change before it can be saved.";
  if (refused > 1) return `${refused} things in the file must change before it can be saved.`;
  return `The file can be used: ${r.services.length} ${r.services.length === 1 ? "service" : "services"}.`;
}

/** What the control plane read in the file, and the variables it uses. */
function Reading({
  app,
  result,
  stale,
  saved,
  drafts,
  removed,
  onDraft,
  onRemove,
}: {
  app: string;
  result: CheckComposeFileResponse;
  /** The file has changed since. */
  stale: boolean;
  saved: EnvironmentVariable[];
  drafts: Record<string, VariableDraft>;
  removed: string[];
  onDraft: (name: string, draft: VariableDraft) => void;
  onRemove: (name: string) => void;
}) {
  const refused = refusedFindings(result.findings);
  const used = new Set(result.variables.map((v) => v.name));
  const unused = saved.filter((v) => !used.has(v.name) && !removed.includes(v.name));
  return (
    <div className="flex flex-col gap-4">
      {refused.length > 0 && (
        <Notice tone="warning" title="Must change before the file can be saved">
          <Findings label="Must change" groups={refused} />
        </Notice>
      )}
      {result.variables.length > 0 && (
        <fieldset className="flex flex-col gap-3">
          <legend className="mb-2 text-sm font-medium">Variables in the file</legend>
          {result.variables.map((v) => (
            <VariableField
              key={v.name}
              variable={v}
              saved={saved.find((s) => s.name === v.name)}
              draft={drafts[v.name]}
              onDraft={(d) => onDraft(v.name, d)}
            />
          ))}
        </fieldset>
      )}
      {unused.length > 0 && !stale && (
        <section aria-label="Unused variables" className="flex flex-col gap-1 text-sm">
          <h4 className="font-medium">Saved, but not in the file</h4>
          <ul className="divide-y divide-line">
            {unused.map((v) => (
              <li key={v.name} className="flex flex-wrap items-center justify-between gap-2 py-1">
                <span className="font-mono text-xs break-all">{v.name}</span>
                <Button
                  variant="ghost"
                  onClick={() => onRemove(v.name)}
                  aria-label={`Remove ${v.name}`}
                >
                  Remove
                </Button>
              </li>
            ))}
          </ul>
        </section>
      )}
      {result.services.length > 0 && (
        <section aria-label="Services in the file" className="flex flex-col gap-2">
          <h4 className="text-sm font-medium">Services in the file</h4>
          <Services app={app} services={result.services} />
        </section>
      )}
      <NoEffect findings={result.findings} />
    </div>
  );
}

function VariableField({
  variable: v,
  saved,
  draft,
  onDraft,
}: {
  variable: ComposeVariable;
  saved?: EnvironmentVariable;
  draft?: VariableDraft;
  onDraft: (draft: VariableDraft) => void;
}) {
  const now = draft ?? {
    value: saved?.value ?? "",
    secret: saved?.secret ?? looksSecret(v.name),
  };
  const kept = saved?.secret && now.value === "";
  const hint = kept
    ? "A secret is set. Leave this empty to keep it."
    : v.defaultValue
      ? `Empty for the file's own: ${v.defaultValue}`
      : v.required
        ? "The file needs it."
        : undefined;
  return (
    <div className="grid items-start gap-x-4 gap-y-2 sm:grid-cols-[1fr_max-content]">
      <Field
        label={v.name}
        value={now.value}
        onChange={(e) => onDraft({ ...now, value: e.target.value })}
        type={now.secret ? "password" : "text"}
        hint={hint}
        autoComplete={now.secret ? "new-password" : "off"}
        spellCheck={false}
      />
      <div className="sm:pt-8">
        <Checkbox
          label="Secret"
          aria-label={`${v.name} is a secret`}
          checked={kept ? true : now.secret}
          disabled={kept}
          onChange={(e) => onDraft({ ...now, secret: e.target.checked })}
        />
      </div>
    </div>
  );
}
