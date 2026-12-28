// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { StatusEditorService, type StatusPlace } from "@innkeeper/api";
import { Badge, Button, Card, Field, Notice } from "@innkeeper/ui";
import { type FormEvent, useState } from "react";
import { formatTime } from "../../lib/format.ts";
import { can, Permission, useCurrentUser } from "../../lib/session.ts";
import { useAction } from "../domains/useAction.ts";

/** The bucket at another provider in which the status page is, too (ADR-0055, decisions 16 to 20). */
export function StatusPlaceCard({
  place: p,
  onDone,
}: {
  place: StatusPlace | undefined;
  onDone: () => Promise<unknown>;
}) {
  const { data: me } = useCurrentUser();
  const may = can(me, Permission.SettingsManage);
  const [connects, setConnects] = useState(false);
  const [left, setLeft] = useState<string[]>([]);
  return (
    <Card
      title="When your server is away"
      description={
        p
          ? "The page is at another provider, too. If that hears nothing from your server for four minutes, it says so."
          : "This page is on your own server. When that is away, so is the page, and that is when most people look for it. A bucket at another provider keeps a copy that says by itself that your server is silent."
      }
    >
      <div className="flex flex-col gap-4 text-sm">
        {left.length > 0 && (
          <Notice tone="warning" title="Something is left there">
            Innkeeper could not delete these files in the bucket: {left.join(", ")}. Delete them on
            your provider's page. Whoever has the address reads there that your server is silent.
          </Notice>
        )}
        {p && (
          <Connected
            place={p}
            onEdit={may && !connects ? () => setConnects(true) : undefined}
            onDone={onDone}
            onGone={setLeft}
          />
        )}
        {connects && (
          <Connect
            place={p}
            onCancel={() => setConnects(false)}
            onDone={async () => {
              setConnects(false);
              setLeft([]);
              await onDone();
            }}
          />
        )}
        {!p &&
          !connects &&
          (may ? (
            <div>
              <Button onClick={() => setConnects(true)}>Connect a bucket…</Button>
            </div>
          ) : (
            <p className="text-fg-muted">An administrator can connect one here.</p>
          ))}
      </div>
    </Card>
  );
}

function Connected({
  place: p,
  onEdit,
  onDone,
  onGone,
}: {
  place: StatusPlace;
  /** Gives it another key. Only for those who may change the settings. */
  onEdit?: () => void;
  onDone: () => Promise<unknown>;
  onGone: (left: string[]) => void;
}) {
  const client = createClient(StatusEditorService, useTransport());
  const { busy, error, run } = useAction(onDone);
  const [asked, setAsked] = useState(false);
  const page = `${p.address}index.html`;
  return (
    <div className="flex flex-col gap-3">
      <div className="flex flex-wrap items-center gap-2">
        <a
          href={page}
          target="_blank"
          rel="noopener noreferrer"
          className="font-medium break-all underline underline-offset-4"
        >
          {page}
        </a>
        <Badge tone={p.problem ? "danger" : "success"}>{p.problem ? "Not right" : "Works"}</Badge>
      </div>
      <p className="break-words text-fg-muted">
        {`In the bucket ${p.bucket} at ${p.endpoint}. A stranger last read there on ${formatTime(p.rightAt)} that all is up to date.`}
      </p>
      {p.problem && (
        <Notice tone="danger" title={`It has not been right since ${formatTime(p.problemSince)}`}>
          <p className="break-words">{`What is wrong: ${p.problem.replace(/\.$/, "")}.`}</p>
          <p>
            Innkeeper tries again each minute.
            {p.leftOut && " Until it works, links lead to the page on your server."}
          </p>
        </Notice>
      )}
      <p>
        If your server is away and you know more, write it into a file <code>note.txt</code>, and
        put that into the bucket on your provider's page. Visitors read it there. The recovery kit
        says so, too, if you take a new one.
      </p>
      <div className="flex flex-wrap gap-3">
        <Button
          size="sm"
          busy={busy === "try"}
          onClick={() => void run("try", () => client.tryStatusPlace({}))}
        >
          Write it there now
        </Button>
        {onEdit && !asked && (
          <>
            <Button size="sm" onClick={onEdit}>
              Another key or address…
            </Button>
            <Button size="sm" onClick={() => setAsked(true)}>
              Disconnect the bucket…
            </Button>
          </>
        )}
      </div>
      {asked && (
        <Notice tone="warning" title="Disconnect the bucket?">
          <p>
            Innkeeper deletes the page there, and forgets the key. When your server is away, nobody
            can read the status page any more.
          </p>
          <div className="mt-3 flex flex-wrap gap-3">
            <Button
              variant="danger"
              busy={busy === "remove"}
              onClick={() =>
                void run("remove", async () =>
                  onGone((await client.disconnectStatusPlace({})).left),
                )
              }
            >
              Disconnect it
            </Button>
            <Button onClick={() => setAsked(false)}>Keep it</Button>
          </div>
        </Notice>
      )}
      {error && <Notice tone="danger">{error}</Notice>}
    </div>
  );
}

function Connect({
  place: p,
  onCancel,
  onDone,
}: {
  place: StatusPlace | undefined;
  onCancel: () => void;
  onDone: () => Promise<unknown>;
}) {
  const client = createClient(StatusEditorService, useTransport());
  const { busy, error, run } = useAction(onDone);
  const [endpoint, setEndpoint] = useState(p?.endpoint ?? "");
  const [bucket, setBucket] = useState(p?.bucket ?? "");
  const [region, setRegion] = useState(p?.region ?? "");
  const [accessKeyId, setAccessKeyId] = useState(p?.accessKeyId ?? "");
  const [secretAccessKey, setSecretAccessKey] = useState("");
  const [address, setAddress] = useState(p?.address ?? "");
  return (
    <form
      aria-label="Connect a bucket"
      onSubmit={(e: FormEvent) => {
        e.preventDefault();
        void run("connect", () =>
          client.connectStatusPlace({
            endpoint,
            bucket,
            region,
            accessKeyId,
            secretAccessKey,
            address,
          }),
        );
      }}
      className="flex flex-col gap-5 rounded-lg border border-line bg-canvas p-4"
    >
      {!p && (
        <ol className="flex list-decimal flex-col gap-1 pl-5">
          <li>Take another provider than the one that has your server.</li>
          <li>Make a new bucket there, for this page alone, and let everybody read it.</li>
          <li>Make a key that may read, write and delete in this bucket, and nowhere else.</li>
        </ol>
      )}
      <div className="grid items-start gap-4 sm:grid-cols-2">
        <Field
          label="Endpoint"
          hint="Such as https://s3.eu-central-1.amazonaws.com."
          required
          disabled={!!p}
          autoComplete="off"
          spellCheck={false}
          value={endpoint}
          onChange={(e) => setEndpoint(e.target.value)}
        />
        <Field
          label="Bucket"
          required
          disabled={!!p}
          autoComplete="off"
          spellCheck={false}
          value={bucket}
          onChange={(e) => setBucket(e.target.value)}
        />
        <Field
          label="Access key"
          required
          autoComplete="off"
          spellCheck={false}
          value={accessKeyId}
          onChange={(e) => setAccessKeyId(e.target.value)}
        />
        <Field
          label="Secret key"
          type="password"
          required
          autoComplete="off"
          value={secretAccessKey}
          onChange={(e) => setSecretAccessKey(e.target.value)}
        />
        <Field
          label="Region"
          hint="May be empty: most storages say it themselves."
          autoComplete="off"
          spellCheck={false}
          value={region}
          onChange={(e) => setRegion(e.target.value)}
        />
        <Field
          label="Address for visitors"
          hint="Empty: the bucket's name before the endpoint. At Cloudflare, the domain that you gave the bucket."
          autoComplete="off"
          spellCheck={false}
          value={address}
          onChange={(e) => setAddress(e.target.value)}
        />
      </div>
      {error && <Notice tone="danger">{error}</Notice>}
      <div className="flex flex-wrap gap-3">
        <Button type="submit" variant="primary" busy={busy === "connect"}>
          {p ? "Save" : "Connect it"}
        </Button>
        <Button onClick={onCancel}>Cancel</Button>
      </div>
      <p className="text-fg-muted">
        Innkeeper puts the page there now, and reads it as a stranger does.
      </p>
    </form>
  );
}
