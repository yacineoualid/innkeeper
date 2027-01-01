// SPDX-License-Identifier: AGPL-3.0-only

import type { MessageInitShape } from "@bufbuild/protobuf";
import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import {
  type Database,
  DatabaseEngine,
  type DatabaseGrantSchema,
  DatabasePreset,
  DatabaseService,
} from "@innkeeper/api";
import { Button, Field, Notice, SegmentedControl, SelectField } from "@innkeeper/ui";
import { Plus } from "lucide-react";
import { type FormEvent, useState } from "react";
import { checkDatabaseName, presetLabels } from "../../../lib/databases.ts";
import { errorMessage } from "../../../lib/errors.ts";
import type { Credentials } from "./Credentials.tsx";

type EngineChoice = "mariadb" | "postgresql";

const engineOf: Record<EngineChoice, DatabaseEngine> = {
  mariadb: DatabaseEngine.MARIADB,
  postgresql: DatabaseEngine.POSTGRESQL,
};

const engineOptions = [
  { value: "mariadb" as const, label: "MariaDB" },
  { value: "postgresql" as const, label: "PostgreSQL" },
];

/** Access to each of the project's databases of one engine. */
export function GrantFields({
  databases,
  value,
  onChange,
}: {
  databases: Database[];
  value: Record<string, DatabasePreset>;
  onChange: (value: Record<string, DatabasePreset>) => void;
}) {
  if (databases.length === 0) {
    return <p className="text-sm text-fg-muted">No database of this kind yet.</p>;
  }
  return (
    <div className="flex flex-col gap-3">
      {databases.map((d) => (
        <SelectField
          key={d.id}
          label={`Access to ${d.name}`}
          value={String(value[d.id] ?? DatabasePreset.UNSPECIFIED)}
          onChange={(e) => onChange({ ...value, [d.id]: Number(e.target.value) as DatabasePreset })}
        >
          {[
            DatabasePreset.UNSPECIFIED,
            DatabasePreset.ALL,
            DatabasePreset.READ_WRITE,
            DatabasePreset.READ_ONLY,
          ].map((p) => (
            <option key={p} value={String(p)}>
              {presetLabels[p]}
            </option>
          ))}
        </SelectField>
      ))}
    </div>
  );
}

export function grantsFrom(
  value: Record<string, DatabasePreset>,
): MessageInitShape<typeof DatabaseGrantSchema>[] {
  return Object.entries(value)
    .filter(([, p]) => p !== DatabasePreset.UNSPECIFIED)
    .map(([databaseId, preset]) => ({ databaseId, preset }));
}

/** Makes a user of the databases, whose password is there once. */
export function NewUser({
  projectId,
  projectName,
  databases,
  onCreated,
}: {
  projectId: string;
  projectName: string;
  databases: Database[];
  onCreated: (c: Credentials) => Promise<unknown>;
}) {
  const transport = useTransport();
  const [engine, setEngine] = useState<EngineChoice>("mariadb");
  const [name, setName] = useState("");
  const [grants, setGrants] = useState<Record<string, DatabasePreset>>({});
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const sameEngine = databases.filter((d) => d.engine === engineOf[engine]);

  async function create(event: FormEvent) {
    event.preventDefault();
    const wanted = name.trim();
    const problem = checkDatabaseName(wanted, "user");
    if (problem) {
      setError(problem);
      return;
    }
    setBusy(true);
    setError(undefined);
    try {
      const chosen = grantsFrom(grants).filter((g) =>
        sameEngine.some((d) => d.id === g.databaseId),
      );
      const res = await createClient(DatabaseService, transport).createDatabaseUser({
        projectId,
        engine: engineOf[engine],
        name: wanted,
        grants: chosen,
      });
      setName("");
      setGrants({});
      const first = sameEngine.find((d) => d.id === chosen[0]?.databaseId) ?? sameEngine[0];
      await onCreated({
        user: res.user?.name ?? wanted,
        password: res.password,
        engine: engineOf[engine],
        host: first?.host ?? "",
        port: first?.port ?? 0,
        database: first?.name,
      });
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <form
      onSubmit={create}
      noValidate
      aria-label="New database user"
      className="flex flex-col gap-4"
    >
      <SegmentedControl
        legend="Engine"
        name={`new-user-engine-${projectId}`}
        options={engineOptions}
        value={engine}
        onChange={setEngine}
      />
      <Field
        label="User name"
        hint={`Its full name is ${projectName}_ and this.`}
        value={name}
        onChange={(e) => setName(e.target.value)}
        autoComplete="off"
        autoCapitalize="none"
        spellCheck={false}
        maxLength={32}
      />
      <GrantFields databases={sameEngine} value={grants} onChange={setGrants} />
      {error && <Notice tone="danger">{error}</Notice>}
      <div>
        <Button type="submit" size="md" variant="primary" busy={busy}>
          {!busy && <Plus aria-hidden size={16} />}
          Add this user
        </Button>
      </div>
    </form>
  );
}
