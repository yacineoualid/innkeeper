// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  type FtpAccount,
  type FtpConnection,
  FtpService,
  type ListFtpAccountsResponse,
  SiteService,
} from "@innkeeper/api";
import { Badge, Button, Card, Checkbox, Field, Notice, SelectField } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { type FormEvent, type ReactNode, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";
import {
  allFolders,
  checkFtpName,
  doingText,
  folderChoices,
  folderText,
  ftpUse,
  otherFolder,
} from "../../lib/ftp.ts";
import { can, Permission, useCurrentUser } from "../../lib/session.ts";
import { StepUpCancelled } from "../../lib/stepup.ts";
import { useStepUp } from "../StepUp.tsx";
import { CopyField } from "./CopyField.tsx";

interface NewPassword {
  /** The account that has it, or nothing for a new one: it is shown where somebody asked for it. */
  accountId?: string;
  login: string;
  password: string;
}

/** A project's FTP accounts, and who is connected (ADR-0062). */
export function FtpAccounts({
  projectId,
  projectName,
  nodeId,
  canManage,
}: {
  projectId: string;
  projectName: string;
  /** Its server, for the staff. */
  nodeId: string;
  canManage: boolean;
}) {
  const me = useCurrentUser().data;
  const { data, error, refetch } = useQuery(FtpService.method.listFtpAccounts, { projectId });
  const [adding, setAdding] = useState(false);
  const [made, setMade] = useState<NewPassword>();
  const mayTurnOn = can(me, Permission.NodesManage) && nodeId !== "";
  // Whoever cannot have it need not read about it.
  if (!error && (!data || (!data.on && data.accounts.length === 0 && !mayTurnOn))) return null;
  const passwordNotice = made && data && (
    <FtpPasswordNotice made={made} settings={data} onDone={() => setMade(undefined)} />
  );
  return (
    <Card
      title="FTP"
      description="For programs and devices that know nothing else. SFTP with a key is safer where a program can do it."
    >
      <div className="flex flex-col gap-4">
        {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
        {data && !data.on && (
          <Notice tone="info">
            {data.accounts.length > 0
              ? "FTP is off on this server, so nobody can use these accounts."
              : "FTP is off on this server."}{" "}
            {mayTurnOn ? (
              <Link
                to="/console/servers/$serverId"
                params={{ serverId: nodeId }}
                className="underline underline-offset-4"
              >
                Turn it on
              </Link>
            ) : (
              "Your host can turn it on."
            )}
          </Notice>
        )}
        {data?.problem && <Notice tone="warning">{data.problem}</Notice>}
        {data && data.accounts.length > 0 && (
          <ul aria-label="FTP accounts" className="divide-y divide-line">
            {data.accounts.map((a) => (
              <AccountItem
                key={a.id}
                account={a}
                watchedSince={data.watchedSince}
                canManage={canManage}
                onChange={refetch}
                onPassword={setMade}
              >
                {made?.accountId === a.id && passwordNotice}
              </AccountItem>
            ))}
          </ul>
        )}
        {data?.on && data.accounts.length === 0 && (
          <p className="text-sm text-fg-muted">
            No accounts yet. Each has a login and a password of its own, and sees one folder or all
            files.
          </p>
        )}
        {data?.on && data.accounts.length > 0 && <Settings settings={data} />}
        {data?.on && data.accounts.length > 0 && (
          <Connections projectId={projectId} accounts={data.accounts} canManage={canManage} />
        )}
        {made && !made.accountId && passwordNotice}
        {canManage &&
          data &&
          (data.on || data.accounts.length > 0) &&
          (adding ? (
            <NewAccount
              projectId={projectId}
              projectName={projectName}
              onCancel={() => setAdding(false)}
              onCreated={async (m) => {
                setMade(m);
                await refetch();
                setAdding(false);
              }}
            />
          ) : data.accounts.length < data.most ? (
            <div>
              <Button onClick={() => setAdding(true)}>Add an FTP account</Button>
            </div>
          ) : (
            <p className="text-sm text-fg-muted">
              The project has {data.most} accounts, which is the most. Remove one that nobody uses.
            </p>
          ))}
      </div>
    </Card>
  );
}

/** Where a program connects to. */
function Settings({ settings }: { settings: ListFtpAccountsResponse }) {
  const c = settings.connection;
  if (!c?.host) return null;
  return (
    <p className="text-sm text-fg-muted">
      Programs connect to <span className="font-mono break-all">{c.host}</span>, port {c.port}, with
      encryption: many call it “explicit FTP over TLS”. If a program asks for “implicit”, it is port{" "}
      {c.implicitPort}. Without encryption, nobody gets in.
    </p>
  );
}

/** A new password, with all that a program asks for. */
function FtpPasswordNotice({
  made,
  settings,
  onDone,
}: {
  made: NewPassword;
  settings: ListFtpAccountsResponse;
  onDone: () => void;
}) {
  return (
    <Notice tone="info" title={`The password for ${made.login}`}>
      <div className="flex flex-col gap-3">
        <p>
          It is shown only now: Innkeeper keeps only what it is checked against. If it is lost, make
          another one.
        </p>
        {settings.connection?.host && (
          <CopyField caption="Server" label="Server" value={settings.connection.host} />
        )}
        <CopyField caption="User name" label="User name" value={made.login} />
        <CopyField caption="Password" label="Password" value={made.password} />
        <div>
          <Button onClick={onDone}>Done</Button>
        </div>
      </div>
    </Notice>
  );
}

function AccountItem({
  account: a,
  watchedSince,
  canManage,
  onChange,
  onPassword,
  children,
}: {
  account: FtpAccount;
  watchedSince: string;
  canManage: boolean;
  onChange: () => Promise<unknown>;
  onPassword: (made: NewPassword | undefined) => void;
  /** Its new password. */
  children: ReactNode;
}) {
  const transport = useTransport();
  const [open, setOpen] = useState<"password" | "folder" | "remove">();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const toggle = (what: "password" | "folder" | "remove") => {
    setError(undefined);
    setOpen(open === what ? undefined : what);
  };

  async function remove() {
    setBusy(true);
    setError(undefined);
    try {
      await createClient(FtpService, transport).removeFtpAccount({ id: a.id });
      await onChange();
    } catch (e) {
      setError(errorMessage(e));
      setBusy(false);
    }
  }

  return (
    <li className="flex flex-col gap-3 py-3">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="flex min-w-0 flex-col gap-1">
          <div className="flex flex-wrap items-center gap-2">
            <h3 className="font-medium break-all">{a.login}</h3>
            {a.readOnly && <Badge tone="neutral">Read-only</Badge>}
            {a.problem && <Badge tone="warning">Off</Badge>}
          </div>
          <p className="text-sm text-fg-muted">
            {folderText(a.folder)}
            {ftpUse(a, watchedSince) && `, ${ftpUse(a, watchedSince)}`}
          </p>
          {a.problem && <p className="text-sm">{a.problem}</p>}
        </div>
        {canManage && (
          <div className="flex flex-wrap gap-2">
            <Button
              aria-label={`Password of ${a.login}`}
              aria-expanded={open === "password"}
              onClick={() => toggle("password")}
            >
              Password
            </Button>
            <Button
              aria-label={`Folder of ${a.login}`}
              aria-expanded={open === "folder"}
              onClick={() => toggle("folder")}
            >
              Folder
            </Button>
            <Button
              aria-label={`Remove ${a.login}`}
              aria-expanded={open === "remove"}
              onClick={() => toggle("remove")}
            >
              Remove
            </Button>
          </div>
        )}
      </div>
      {children}
      {open === "password" && (
        <AccountPassword
          account={a}
          onDone={async (made) => {
            onPassword(made);
            await onChange();
            setOpen(undefined);
          }}
        />
      )}
      {open === "folder" && (
        <AccountFolder
          account={a}
          onDone={async () => {
            await onChange();
            setOpen(undefined);
          }}
        />
      )}
      {open === "remove" && (
        <div className="flex flex-col gap-2 text-sm">
          <p>
            Whoever is connected with it is disconnected, and nobody can sign in with it any more.
            Its files stay.
          </p>
          <div className="flex gap-2">
            <Button variant="danger" busy={busy} onClick={() => void remove()}>
              Remove the account
            </Button>
            <Button onClick={() => setOpen(undefined)} disabled={busy}>
              Keep
            </Button>
          </div>
        </div>
      )}
      {error && <Notice tone="danger">{error}</Notice>}
    </li>
  );
}

function PasswordChoice({
  own,
  onOwn,
  password,
  onPassword,
}: {
  own: boolean;
  onOwn: (v: boolean) => void;
  password: string;
  onPassword: (v: string) => void;
}) {
  return (
    <>
      <Checkbox
        label="Type a password of your own"
        hint="Otherwise Innkeeper makes one that nobody guesses, and shows it once."
        checked={own}
        onChange={(e) => onOwn(e.target.checked)}
      />
      {own && (
        <Field
          label="Password"
          type="password"
          value={password}
          onChange={(e) => onPassword(e.target.value)}
          hint="At least 12 characters, and one that is used nowhere else."
          autoComplete="new-password"
        />
      )}
    </>
  );
}

function AccountPassword({
  account: a,
  onDone,
}: {
  account: FtpAccount;
  onDone: (made: NewPassword | undefined) => Promise<void>;
}) {
  const transport = useTransport();
  const stepUp = useStepUp();
  const [own, setOwn] = useState(false);
  const [password, setPassword] = useState("");
  const [error, setError] = useState<string>();
  const [busy, setBusy] = useState(false);

  async function save(e: FormEvent) {
    e.preventDefault();
    setError(undefined);
    if (own && !password) {
      setError("Enter the password, or let Innkeeper make one.");
      return;
    }
    setBusy(true);
    try {
      const res = await stepUp(() =>
        createClient(FtpService, transport).setFtpPassword({
          id: a.id,
          password: own ? password : "",
        }),
      );
      await onDone(
        res.password ? { accountId: a.id, login: a.login, password: res.password } : undefined,
      );
    } catch (e) {
      if (!(e instanceof StepUpCancelled)) setError(errorMessage(e));
      setBusy(false);
    }
  }

  return (
    <form
      aria-label={`New password for ${a.login}`}
      noValidate
      onSubmit={(e) => void save(e)}
      className="flex flex-col gap-3 rounded-md border border-line p-4"
    >
      <p className="text-sm">
        {a.hasPassword
          ? "The password that it has no longer lets anybody in, and whoever is connected with it is disconnected."
          : "It has no password yet."}
      </p>
      <PasswordChoice own={own} onOwn={setOwn} password={password} onPassword={setPassword} />
      {error && <Notice tone="danger">{error}</Notice>}
      <div>
        <Button type="submit" variant="primary" busy={busy}>
          Set a new password
        </Button>
      </div>
    </form>
  );
}

/** Which folder an account sees, and whether it can change what is in there. */
function FolderFields({
  projectId,
  choice,
  onChoice,
  folder,
  onFolder,
  readOnly,
  onReadOnly,
}: {
  projectId: string;
  choice: string;
  onChoice: (v: string) => void;
  folder: string;
  onFolder: (v: string) => void;
  readOnly: boolean;
  onReadOnly: (v: boolean) => void;
}) {
  const { data } = useQuery(SiteService.method.listSites, { projectId });
  const choices = folderChoices(data?.sites ?? []);
  // One that was chosen before its site went is typed.
  const known = choice === otherFolder || choices.some((c) => c.folder === choice);
  return (
    <>
      <SelectField
        label="What it sees"
        value={known ? choice : otherFolder}
        onChange={(e) => onChoice(e.target.value)}
      >
        {choices.map((c) => (
          <option key={c.folder} value={c.folder}>
            {c.label}
          </option>
        ))}
        <option value={otherFolder}>Another folder</option>
      </SelectField>
      {(choice === otherFolder || !known) && (
        <Field
          label="Folder"
          value={choice === otherFolder ? folder : choice}
          onChange={(e) => {
            onChoice(otherFolder);
            onFolder(e.target.value);
          }}
          hint="In the project, such as uploads/camera. It is made if it is not there."
          autoCapitalize="none"
          autoComplete="off"
          spellCheck={false}
          className="font-mono"
        />
      )}
      <Checkbox
        label="Only read"
        hint="It can download, and change nothing."
        checked={readOnly}
        onChange={(e) => onReadOnly(e.target.checked)}
      />
      <p className="text-xs text-fg-muted">
        A folder is not a border between people who do not trust each other: whoever can change the
        files of a site can put a program there, and that can read all of the project.
      </p>
    </>
  );
}

const chosen = (choice: string, folder: string) =>
  choice === otherFolder ? folder.trim() : choice === allFolders ? "" : choice;

function AccountFolder({
  account: a,
  onDone,
}: {
  account: FtpAccount;
  onDone: () => Promise<void>;
}) {
  const transport = useTransport();
  const stepUp = useStepUp();
  const [choice, setChoice] = useState(a.folder || allFolders);
  const [folder, setFolder] = useState(a.folder);
  const [readOnly, setReadOnly] = useState(a.readOnly);
  const [error, setError] = useState<string>();
  const [busy, setBusy] = useState(false);

  async function save(e: FormEvent) {
    e.preventDefault();
    setError(undefined);
    if (choice === otherFolder && !folder.trim()) {
      setError("Enter the folder, or choose all files.");
      return;
    }
    setBusy(true);
    try {
      await stepUp(() =>
        createClient(FtpService, transport).updateFtpAccount({
          id: a.id,
          folder: chosen(choice, folder),
          readOnly,
        }),
      );
      await onDone();
    } catch (e) {
      if (!(e instanceof StepUpCancelled)) setError(errorMessage(e));
      setBusy(false);
    }
  }

  return (
    <form
      aria-label={`What ${a.login} sees`}
      noValidate
      onSubmit={(e) => void save(e)}
      className="flex flex-col gap-3 rounded-md border border-line p-4"
    >
      <FolderFields
        projectId={a.projectId}
        choice={choice}
        onChoice={setChoice}
        folder={folder}
        onFolder={setFolder}
        readOnly={readOnly}
        onReadOnly={setReadOnly}
      />
      {error && <Notice tone="danger">{error}</Notice>}
      <div>
        <Button type="submit" variant="primary" busy={busy}>
          Save
        </Button>
      </div>
    </form>
  );
}

function NewAccount({
  projectId,
  projectName,
  onCancel,
  onCreated,
}: {
  projectId: string;
  projectName: string;
  onCancel: () => void;
  onCreated: (made: NewPassword | undefined) => Promise<void>;
}) {
  const transport = useTransport();
  const stepUp = useStepUp();
  const [name, setName] = useState("");
  const [choice, setChoice] = useState(allFolders);
  const [folder, setFolder] = useState("");
  const [readOnly, setReadOnly] = useState(false);
  const [own, setOwn] = useState(false);
  const [password, setPassword] = useState("");
  const [nameError, setNameError] = useState<string>();
  const [error, setError] = useState<string>();
  const [busy, setBusy] = useState(false);

  async function create(e: FormEvent) {
    e.preventDefault();
    // Whoever types the whole login means the same.
    const typed = name.trim().toLowerCase();
    const short = typed.endsWith(`@${projectName}`)
      ? typed.slice(0, -projectName.length - 1)
      : typed;
    const wrong = checkFtpName(short);
    setNameError(wrong);
    setError(undefined);
    if (wrong) return;
    if (choice === otherFolder && !folder.trim()) {
      setError("Enter the folder, or choose all files.");
      return;
    }
    if (own && !password) {
      setError("Enter the password, or let Innkeeper make one.");
      return;
    }
    setBusy(true);
    try {
      const res = await stepUp(() =>
        createClient(FtpService, transport).createFtpAccount({
          projectId,
          name: short,
          folder: chosen(choice, folder),
          readOnly,
          password: own ? password : "",
        }),
      );
      await onCreated(
        res.password && res.account
          ? { login: res.account.login, password: res.password }
          : undefined,
      );
    } catch (e) {
      if (!(e instanceof StepUpCancelled)) setError(errorMessage(e));
      setBusy(false);
    }
  }

  return (
    <form
      aria-label="New FTP account"
      noValidate
      onSubmit={(e) => void create(e)}
      className="flex flex-col gap-3 rounded-md border border-line p-4"
    >
      <h3 className="font-medium">Add an FTP account</h3>
      <Field
        label="Name"
        value={name}
        onChange={(e) => setName(e.target.value)}
        hint={`Before @${projectName}, such as designer.`}
        error={nameError}
        maxLength={100}
        autoCapitalize="none"
        autoComplete="off"
        spellCheck={false}
      />
      <FolderFields
        projectId={projectId}
        choice={choice}
        onChoice={setChoice}
        folder={folder}
        onFolder={setFolder}
        readOnly={readOnly}
        onReadOnly={setReadOnly}
      />
      <PasswordChoice own={own} onOwn={setOwn} password={password} onPassword={setPassword} />
      {error && <Notice tone="danger">{error}</Notice>}
      <div className="flex flex-wrap gap-2">
        <Button type="submit" variant="primary" busy={busy}>
          Create the account
        </Button>
        <Button disabled={busy} onClick={onCancel}>
          Cancel
        </Button>
      </div>
    </form>
  );
}

/** Who is connected right now. The server is asked every few seconds. */
function Connections({
  projectId,
  accounts,
  canManage,
}: {
  projectId: string;
  accounts: FtpAccount[];
  canManage: boolean;
}) {
  const { data, error, refetch } = useQuery(
    FtpService.method.listFtpConnections,
    { projectId },
    { refetchInterval: 10_000, retry: false },
  );
  const logins = new Map(accounts.map((a) => [a.id, a.login]));
  return (
    <section
      aria-labelledby="ftp-connections"
      className="flex flex-col gap-2 border-t border-line pt-4"
    >
      <h3 id="ftp-connections" className="font-medium">
        Connected now
      </h3>
      {error && <p className="text-sm text-fg-muted">{errorMessage(error)}</p>}
      {data && data.connections.length === 0 && (
        <p className="text-sm text-fg-muted">Nobody is connected.</p>
      )}
      {data && data.connections.length > 0 && (
        <ul aria-label="FTP connections" className="divide-y divide-line">
          {data.connections.map((c) => (
            <ConnectionItem
              key={c.id}
              projectId={projectId}
              connection={c}
              login={logins.get(c.ftpAccountId) ?? "An account that was removed"}
              canManage={canManage}
              onEnded={refetch}
            />
          ))}
        </ul>
      )}
    </section>
  );
}

function ConnectionItem({
  projectId,
  connection: c,
  login,
  canManage,
  onEnded,
}: {
  projectId: string;
  connection: FtpConnection;
  login: string;
  canManage: boolean;
  onEnded: () => Promise<unknown>;
}) {
  const transport = useTransport();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();

  async function end() {
    setBusy(true);
    setError(undefined);
    try {
      await createClient(FtpService, transport).endFtpConnection({ projectId, connectionId: c.id });
      await onEnded();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <li className="flex flex-col gap-2 py-2">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="min-w-0 text-sm">
          <p className="break-all">
            {login} from <span className="font-mono">{c.address}</span>
          </p>
          <p className="break-all text-fg-muted">
            {doingText(c)}, since {formatTime(c.since)}
          </p>
        </div>
        {canManage && (
          <Button
            busy={busy}
            aria-label={`End the connection of ${login} from ${c.address}`}
            onClick={() => void end()}
          >
            End
          </Button>
        )}
      </div>
      {error && <Notice tone="danger">{error}</Notice>}
    </li>
  );
}
