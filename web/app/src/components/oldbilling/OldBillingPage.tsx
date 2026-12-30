// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  OldBillingService,
  type OldBook,
  type OldReason,
  type ReadOldBillingResponse,
} from "@innkeeper/api";
import {
  Button,
  Card,
  Dialog,
  DialogClose,
  Notice,
  SegmentedControl,
  Spinner,
} from "@innkeeper/ui";
import { keepPreviousData, useQueryClient } from "@tanstack/react-query";
import { Upload } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatDate, formatTime } from "../../lib/format.ts";
import { formatBytes } from "../../lib/nodes.ts";
import { saveFile } from "../../lib/saveFile.ts";
import { sendInParts, useUpload } from "../../lib/upload.ts";
import { useAction } from "../domains/useAction.ts";
import { HowItWent } from "../moves/HowItWent.tsx";
import { CopyField } from "../panel/CopyField.tsx";
import { useStepUp } from "../StepUp.tsx";
import { OldClients, type Shown } from "./OldClients.tsx";
import { OldMove } from "./OldMove.tsx";
import { OldProducts } from "./OldProducts.tsx";
import { OldSums } from "./OldSums.tsx";
import { OldTrustCard } from "./OldTrustCard.tsx";
import { OldWordsCard } from "./OldWordsCard.tsx";

/**
 * What would become of the clients of a WHMCS, and of the money (ADR-0070), and the day on which they come
 * (ADR-0071). The try changes nothing here, and can be repeated with a newer dump.
 */
export function OldBillingPage({ canManage }: { canManage: boolean }) {
  const queries = useQueryClient();
  const client = createClient(OldBillingService, useTransport());
  const { data, error, isPending, refetch } = useQuery(
    OldBillingService.method.readOldBilling,
    {},
    {
      placeholderData: keepPreviousData,
      refetchInterval: ({ state: { data } }) =>
        data?.reading || data?.book?.words?.asking ? 2_000 : false,
    },
  );
  const { data: day, refetch: readDay } = useQuery(OldBillingService.method.readOldMove, {});
  // A dump is read in the background, and what the move still needs changes with it.
  const read = `${data?.reading} ${data?.book?.readAt?.seconds}`;
  // biome-ignore lint/correctness/useExhaustiveDependencies: again for each dump
  useEffect(() => void readDay(), [read, readDay]);
  const [chosen, setChosen] = useState<"try" | "move">();
  if (isPending) return <p className="text-fg-muted">Loading…</p>;
  if (!data) return <Notice tone="danger">{errorMessage(error)}</Notice>;
  const book = data.book;
  // What was read goes after a while, and who is here stays.
  const begun = Boolean(day?.stoppedAt) || (day?.here ?? 0) + (day?.back ?? 0) > 0;
  const view = !book && !begun ? undefined : (chosen ?? (begun ? "move" : "try"));
  return (
    <>
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      <Database data={data} canManage={canManage} onChange={() => queries.invalidateQueries()} />
      {view && (
        <SegmentedControl
          legend="What to look at"
          hideLegend
          name="old-view"
          options={[
            { value: "try", label: "The try" },
            { value: "move", label: "The move" },
          ]}
          value={view}
          onChange={setChosen}
        />
      )}
      {view === "move" && (
        <OldMove
          book={book}
          from={data.from}
          canManage={canManage}
          onTry={() => setChosen("try")}
        />
      )}
      {view === "try" &&
        (book ? (
          <Trying book={book} from={data.from} canManage={canManage} onChange={refetch} />
        ) : (
          <p className="text-fg-muted text-sm">What was read of WHMCS is deleted.</p>
        ))}
      {view && canManage && (
        <HowItWent
          what="no domains, no sums of money"
          write={() => client.saveOldBillingReport({})}
        />
      )}
    </>
  );
}

/** What would become of them all, and what is to be decided before. */
function Trying({
  book,
  from,
  canManage,
  onChange,
}: {
  book: OldBook;
  from: string[];
  canManage: boolean;
  onChange: () => Promise<unknown>;
}) {
  const [shown, setShown] = useState<Shown>({ kind: "all" });
  const clients = useRef<HTMLDivElement>(null);
  const show = (s: Shown) => {
    setShown(s);
    clients.current?.scrollIntoView?.({ block: "start" });
    clients.current?.focus();
  };
  return (
    <>
      {book.trust && (
        <OldTrustCard
          key={String(book.readAt?.seconds)}
          trust={book.trust}
          unbilled={book.unbilled}
        />
      )}
      {(canManage || book.words) && (
        <OldWordsCard
          words={book.words}
          day={book.day}
          from={from}
          canManage={canManage}
          onChange={onChange}
        />
      )}
      <OldSums book={book} onShow={(reason: OldReason) => show({ kind: "different", reason })} />
      <ToDecide book={book} onShow={() => show({ kind: "decide" })} />
      <OldProducts book={book} canManage={canManage} onChange={onChange} />
      <div ref={clients} tabIndex={-1} className="outline-none">
        <OldClients
          book={book}
          shown={shown}
          onShown={setShown}
          canManage={canManage}
          onChange={onChange}
        />
      </div>
    </>
  );
}

const command = (tables: string[]) =>
  `mysqldump --single-transaction --no-tablespaces whmcs ${tables.join(" ")} | gzip > whmcs.sql.gz`;

/** The dump: how it gets here, and what was read of the last one. */
function Database({
  data,
  canManage,
  onChange,
}: {
  data: ReadOldBillingResponse;
  canManage: boolean;
  onChange: () => Promise<unknown>;
}) {
  const client = createClient(OldBillingService, useTransport());
  const stepUp = useStepUp();
  const upload = useUpload(
    (file, onProgress, signal) =>
      sendInParts(
        {
          begin: (f) => stepUp(() => client.beginOldBillingUpload(f)),
          part: (offset, part) => client.uploadOldBillingPart({ offset, data: part }),
        },
        file,
        onProgress,
        signal,
      ),
    onChange,
  );
  const { busy, error, run } = useAction(onChange);
  const input = useRef<HTMLInputElement>(null);
  const [asking, setAsking] = useState(false);
  const { book } = data;
  function chosen(file: File | undefined) {
    if (!file) return;
    if (file.size === 0) return upload.setError("This file is empty.");
    if (BigInt(file.size) > data.mostBytes) {
      return upload.setError(
        `This file has ${formatBytes(BigInt(file.size))}, and ${formatBytes(data.mostBytes)} is the most. Take only the tables that are named here, and compress it.`,
      );
    }
    void upload.start(file);
  }
  return (
    <Card
      title="From WHMCS"
      description="See what would become of your clients, and of the money, before you leave WHMCS. The try changes nothing, neither here nor there, and you can do it again with a newer dump. When all is decided, they can move."
    >
      <div className="flex flex-col gap-4">
        {book && (
          <p className="max-w-prose text-sm">
            Read on {formatTime(book.readAt)}
            {book.readBy && ` by ${book.readBy}`}: the database of WHMCS {book.version}, of{" "}
            {book.day ? formatDate(book.day) : "a day that nobody knows"}.
            {book.guessed &&
              " The dump does not say when it was made, so this is the day of its latest bill or payment."}{" "}
            <span className="text-fg-muted">
              The dump itself is deleted. What was read of it goes on{" "}
              {book.keptUntil && formatDate(book.keptUntil)}, if nobody uses it until then.
            </span>
          </p>
        )}
        {data.problem && <Notice tone="danger">{data.problem}</Notice>}
        {data.reading && (
          <p role="status" className="flex items-center gap-2">
            <Spinner /> Innkeeper reads the dump, and deletes it.
          </p>
        )}
        {!data.reading && !upload.sending && canManage && (
          <>
            <details open={!book} className="text-sm">
              <summary className="cursor-pointer font-medium">How to get the database</summary>
              <div className="flex max-w-prose flex-col gap-2 pt-2">
                <p>
                  Run this on the server with WHMCS, with the name of its database in place of{" "}
                  <code className="font-mono">whmcs</code>. These tables are all that is needed.
                  Cards, passwords of your staff, emails and tickets are not among them.
                </p>
                <CopyField label="Command" value={command(data.tables)} />
                <p className="text-fg-muted">
                  A dump by phpMyAdmin works as well, also as .zip. Treat it like a safe: it has
                  everybody's name and address.
                </p>
              </div>
            </details>
            {data.upload && (
              <p className="text-sm">
                {data.upload.name} is not here whole: {formatBytes(data.upload.have)} of{" "}
                {formatBytes(data.upload.size)}. Choose the same file, and it goes on.
              </p>
            )}
            <div className="flex flex-wrap gap-3">
              <input
                ref={input}
                type="file"
                accept=".sql,.gz,.zip"
                aria-label="Dump of the database"
                className="sr-only"
                tabIndex={-1}
                onChange={(e) => {
                  chosen(e.target.files?.[0]);
                  e.target.value = "";
                }}
              />
              <Button
                variant={book ? "secondary" : "primary"}
                onClick={() => input.current?.click()}
              >
                <Upload aria-hidden size={16} />
                {book ? "Read a newer one…" : "Choose the dump…"}
              </Button>
              {book && (
                <>
                  <Button
                    busy={busy === "save"}
                    onClick={() =>
                      void run(
                        "save",
                        async () => {
                          const f = await client.saveOldClients({});
                          saveFile(f.fileName, "text/csv", f.csv);
                        },
                        async () => {},
                      )
                    }
                  >
                    Save the list of clients
                  </Button>
                  <Button onClick={() => setAsking(true)}>Delete all of it…</Button>
                </>
              )}
            </div>
          </>
        )}
        {upload.sending && (
          <div className="flex flex-col gap-2">
            <label className="flex flex-col gap-1 text-sm">
              {upload.sending.name}: {formatBytes(BigInt(upload.sending.have))} of{" "}
              {formatBytes(BigInt(upload.sending.size))}
              <progress
                className="h-2 w-full accent-primary"
                max={upload.sending.size}
                value={upload.sending.have}
              />
            </label>
            {upload.sending.away && (
              <p role="status" className="text-sm text-fg-muted">
                Nobody answers just now. It goes on by itself.
              </p>
            )}
            <div>
              <Button onClick={upload.stop}>Stop</Button>
            </div>
          </div>
        )}
        {(upload.error || error) && <Notice tone="danger">{upload.error ?? error}</Notice>}
      </div>
      <Dialog
        open={asking}
        onOpenChange={setAsking}
        title="Delete what was read?"
        description="What was read of WHMCS goes, and so do all of your answers. WHMCS and your customers here stay as they are."
      >
        <div className="flex flex-wrap justify-end gap-3">
          <DialogClose asChild>
            <Button>Keep it</Button>
          </DialogClose>
          <Button
            variant="danger"
            busy={busy === "forget"}
            onClick={() =>
              void run("forget", () => client.forgetOldBilling({})).then(
                (ok) => ok && setAsking(false),
              )
            }
          >
            Delete it
          </Button>
        </div>
      </Dialog>
    </Card>
  );
}

/** What is still open. When nothing is, one could move. */
function ToDecide({ book, onShow }: { book: OldBook; onShow: () => void }) {
  const o = book.open;
  if (!o) return null;
  const parts = (
    [
      [o.products, "product", "products"],
      [o.clients, "client", "clients"],
      [o.services, "service", "services"],
      [o.addons, "addon", "addons"],
      [o.domains, "domain", "domains"],
      [o.items, "billable item", "billable items"],
    ] as const
  )
    .filter(([n]) => n > 0)
    .map(([n, one, many]) => `${n} ${n === 1 ? one : many}`);
  const ofClients = o.clients + o.services + o.addons + o.domains + o.items;
  return (
    <Card title="What has to be decided">
      {parts.length === 0 ? (
        <Notice tone="success">Nothing. All that would come has its place here.</Notice>
      ) : (
        <div className="flex flex-wrap items-center justify-between gap-3">
          <p className="max-w-prose">
            {parts.join(", ")}. Your answers are kept when you read a newer dump, and a service may
            only wait until its server has moved here.
          </p>
          {ofClients > 0 && <Button onClick={onShow}>Show whose they are</Button>}
        </div>
      )}
    </Card>
  );
}
