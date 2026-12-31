// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  type Database,
  DatabaseEngine,
  DatabaseService,
  DatabaseState,
  HostingService,
  LimitKind,
} from "@innkeeper/api";
import {
  Button,
  Checkbox,
  ChoiceGroup,
  CopyButton,
  Dialog,
  Field,
  Notice,
  ShownOnce,
} from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { type FormEvent, type ReactNode, useEffect, useRef, useState } from "react";
import {
  checkDatabaseName,
  connectionUrl,
  engineLabels,
  userNameFor,
} from "../../../lib/databases.ts";
import { errorMessage } from "../../../lib/errors.ts";
import { readDatabaseName } from "../../../lib/windows.ts";
import { Ends, Facts, NoRoom, useRoom, Worked } from "./parts.tsx";

interface Made {
  database: Database;
  user?: string;
  password: string;
}

/** A new database: what it is for and of which kind. Its user and a password come with it. */
export function AddDatabase({
  projectId,
  name,
  onClose,
}: {
  projectId: string;
  name?: string;
  onClose: () => void;
}) {
  const [made, setMade] = useState<Made>();
  const { full, isPending } = useRoom(projectId, LimitKind.DATABASES, !!made);
  const accounts = useQuery(HostingService.method.listAccounts, {});
  const project = accounts.data?.accounts.find((a) => a.id === projectId)?.name;
  let body: ReactNode;
  if (made) {
    body = <Hand made={made} projectId={projectId} onClose={onClose} />;
  } else if (full) {
    body = (
      <NoRoom projectId={projectId} kind={LimitKind.DATABASES} room={full} onClose={onClose} />
    );
  } else if (isPending) {
    body = <p className="text-fg-muted">Loading…</p>;
  } else {
    body = (
      <Form
        projectId={projectId}
        project={project}
        called={name}
        onMade={setMade}
        onClose={onClose}
      />
    );
  }
  return (
    <Dialog
      open
      keep
      onOpenChange={(open) => !open && onClose()}
      title={made ? `${made.database.name} is there` : "Add a database"}
      description={
        made
          ? undefined
          : "WordPress and other apps from here make their own. This is for something that you put in yourself."
      }
    >
      {body}
    </Dialog>
  );
}

function Form({
  projectId,
  project = "…",
  called = "",
  onMade,
  onClose,
}: {
  projectId: string;
  project?: string;
  called?: string;
  onMade: (made: Made) => void;
  onClose: () => void;
}) {
  const client = createClient(DatabaseService, useTransport());
  const queries = useQueryClient();
  const first = useRef<HTMLInputElement>(null);
  useEffect(() => first.current?.focus(), []);
  const [typed, setTyped] = useState(called);
  const [engine, setEngine] = useState(DatabaseEngine.MARIADB);
  const [withUser, setWithUser] = useState(true);
  const [chosen, setChosen] = useState<string>();
  const [tried, setTried] = useState(false);
  const [error, setError] = useState<string>();
  const [busy, setBusy] = useState(false);
  const name = readDatabaseName(typed).replace(/_$/, "");
  const user = readDatabaseName(chosen ?? userNameFor(name, engine));
  const problems = {
    name: name ? checkDatabaseName(name, "database") : "Say in a word or two what it is for.",
    user: withUser ? checkDatabaseName(user, "user") : undefined,
  };

  async function add(e: FormEvent) {
    e.preventDefault();
    setTried(true);
    setError(undefined);
    if (problems.name || problems.user) return;
    setBusy(true);
    try {
      const res = await client.createDatabase({
        projectId,
        engine,
        name,
        userName: withUser ? user : "",
      });
      if (!res.database) throw new Error("The server did not say what it made.");
      onMade({ database: res.database, user: res.user?.name, password: res.password });
      void queries.invalidateQueries();
    } catch (e) {
      setError(errorMessage(e));
      setBusy(false);
    }
  }

  return (
    <form
      aria-label="New database"
      noValidate
      onSubmit={(e) => void add(e)}
      className="flex flex-col gap-4"
    >
      <div className="flex flex-col gap-1.5">
        <Field
          ref={first}
          label="What is it for?"
          value={typed}
          onChange={(e) => setTyped(e.target.value)}
          error={tried ? problems.name : undefined}
          autoCapitalize="none"
          autoComplete="off"
          spellCheck={false}
        />
        <p className="text-fg-muted">
          Its full name is{" "}
          <span className="font-mono text-fg [overflow-wrap:anywhere]">
            {project}_{name || "…"}
          </span>
        </p>
      </div>
      <ChoiceGroup
        legend="Which kind"
        name="engine"
        layout="grid"
        value={engine}
        onChange={setEngine}
        choices={[
          {
            value: DatabaseEngine.MARIADB,
            label: "MariaDB",
            hint: "For PHP: nearly everything that says MySQL",
          },
          {
            value: DatabaseEngine.POSTGRESQL,
            label: "PostgreSQL",
            hint: "For many apps, such as those with Django or Rails",
          },
        ]}
      />
      <Worked
        says={
          withUser
            ? "Its user is made with it, and a password."
            : "No user is made: you let one in yourself."
        }
        stuck={tried && !!problems.user}
      >
        <Checkbox
          label="A user of its own, who may do everything in it"
          checked={withUser}
          onChange={(e) => setWithUser(e.target.checked)}
        />
        {withUser && (
          <Field
            label="User name"
            hint={`${project}_ and this.`}
            value={chosen ?? userNameFor(name, engine)}
            onChange={(e) => setChosen(e.target.value)}
            error={tried ? problems.user : undefined}
            autoCapitalize="none"
            autoComplete="off"
            spellCheck={false}
            maxLength={32}
          />
        )}
      </Worked>
      {error && <Notice tone="danger">{error}</Notice>}
      <Ends>
        <Button type="submit" variant="primary" size="md" busy={busy} className="flex-1">
          Add it
        </Button>
        <Button size="md" disabled={busy} onClick={onClose}>
          Cancel
        </Button>
      </Ends>
    </form>
  );
}

/** What an app asks for to use it. The password is not shown again. */
function Hand({
  made: { database: d, user, password },
  projectId,
  onClose,
}: {
  made: Made;
  projectId: string;
  onClose: () => void;
}) {
  const now = useQuery(
    DatabaseService.method.listDatabases,
    { projectId },
    {
      refetchInterval: (q) =>
        q.state.data?.databases.find((x) => x.id === d.id)?.state === DatabaseState.READY
          ? false
          : 2_000,
    },
  ).data?.databases.find((x) => x.id === d.id);
  const facts: [string, string][] = [
    ["Kind", engineLabels[d.engine]],
    ["Server", d.host],
    ["Port", String(d.port)],
    ["Database", d.name],
    ...(user ? ([["User", user]] as [string, string][]) : []),
  ];
  const text = [
    ...facts.map(([k, v]) => `${k}: ${v}`),
    ...(user
      ? [
          `Password: ${password}`,
          `Address for apps: ${connectionUrl(d.engine, user, password, d.port, d.name)}`,
        ]
      : []),
    "",
  ].join("\n");
  return (
    <div className="flex flex-col gap-4">
      <p role="status" className="text-fg-muted">
        {now?.state === DatabaseState.READY
          ? "It is ready. Only the project's own sites and apps reach it."
          : now?.state === DatabaseState.FAILED
            ? "The server could not make it. The list of databases says why."
            : "The server makes it now, which takes a few seconds."}
      </p>
      {user && (
        <ShownOnce label="Its password" value={password}>
          You see it only now. If it is lost, you make a new one.
        </ShownOnce>
      )}
      <Facts label="What an app asks for" facts={facts} />
      <Ends>
        <CopyButton variant="primary" size="md" className="flex-1" value={text}>
          Copy all of it
        </CopyButton>
        <Button size="md" onClick={onClose}>
          Done
        </Button>
      </Ends>
    </div>
  );
}
