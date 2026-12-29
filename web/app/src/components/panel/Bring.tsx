// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  type Account,
  type BringChoices,
  BringChoicesSchema,
  BringService,
  BringState,
  type BroughtDomain,
  type BroughtRecord,
  DomainPlace,
  MovePart,
  type ReadBringingResponse,
} from "@innkeeper/api";
import {
  Badge,
  Button,
  buttonClasses,
  Card,
  Dialog,
  DialogClose,
  Field,
  Notice,
  Spinner,
} from "@innkeeper/ui";
import { keepPreviousData } from "@tanstack/react-query";
import { Upload } from "lucide-react";
import { type ReactNode, useEffect, useRef, useState } from "react";
import {
  bringGoesOn,
  bringWords,
  checkArchive,
  isBringing,
  placeWords,
  sendArchive,
} from "../../lib/bring.ts";
import { compares, describeComparison } from "../../lib/comparisons.ts";
import { useDebounced } from "../../lib/debounce.ts";
import { errorMessage } from "../../lib/errors.ts";
import { UploadCancelled } from "../../lib/files.ts";
import { formatTime } from "../../lib/format.ts";
import { partName } from "../../lib/moves.ts";
import { formatBytes } from "../../lib/nodes.ts";
import { isStaff, Permission, useCurrentUser } from "../../lib/session.ts";
import { useAction } from "../domains/useAction.ts";
import { ComparedSites } from "../moves/ComparisonCard.tsx";
import { Lines, Report } from "../moves/MoveReport.tsx";
import { CopyField } from "./CopyField.tsx";
import { SectionLink } from "./ProjectNav.tsx";
import { TimeZones } from "./TimeZones.tsx";

/** Whether somebody may bring a site into a project: whoever may remove it. */
const mayBring = (project: Account) => project.permissions.includes(Permission.ProjectsMake);

/** For how long the overview leads to what has to change for the domains. */
const offeredFor = 30 * 24 * 60 * 60 * 1000;

/** On a project's overview: the offer to fill it with a site that somebody has elsewhere. */
export function BringOffer({ project }: { project: Account }) {
  const me = useCurrentUser().data;
  const { data } = useQuery(
    BringService.method.readBringing,
    { projectId: project.id },
    {
      enabled: mayBring(project),
      retry: false,
      refetchInterval: (query) => (bringGoesOn(query.state.data) ? 5_000 : false),
    },
  );
  if (!data) return null;
  const to = (text: string) => (
    <SectionLink
      projectId={project.id}
      section="bring"
      className={buttonClasses({ variant: "primary" })}
    >
      {text}
    </SectionLink>
  );
  if (!isBringing(data)) {
    // The staff have a page for archives.
    if (isStaff(me) || data.notPossible || data.inTheWay.length > 0) return null;
    return (
      <Card title="You have a website already?">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <p className="max-w-prose">
            If it is at a host with cPanel, bring all of it here: files, databases, mailboxes and
            jobs. Your old site goes on meanwhile.
          </p>
          {to("Bring your site here")}
        </div>
      </Card>
    );
  }
  if (data.state === BringState.OPEN) {
    const since = data.openedAt ? Date.now() - Number(data.openedAt.seconds) * 1000 : 0;
    if (since > offeredFor) return null;
  }
  const [title, text] = ((): [string, string] => {
    switch (data.state) {
      case BringState.UNSPECIFIED:
        return ["Your backup is not here whole", "Choose the same file again, and it goes on."];
      case BringState.LOOKING:
      case BringState.FILLING:
      case BringState.EMPTYING:
        return ["Your site is on its way", bringWords(data)];
      case BringState.LOOKED:
        return ["Your backup is here", "Look at what comes along, and bring it into the project."];
      case BringState.FILLED:
        return ["Your site is here", "Nobody else sees it yet. Look at it, and go live."];
      case BringState.OPEN:
        return [
          "Your site is live here",
          "Your visitors come once your domain leads here. See what to change for that.",
        ];
      default:
        return ["Bringing your site broke off", data.problem];
    }
  })();
  return (
    <Card title={title}>
      <div className="flex flex-wrap items-center justify-between gap-3">
        <p className="max-w-prose break-words">{text}</p>
        {to("Go on with it")}
      </div>
    </Card>
  );
}

/** A site of another host comes into this project, by whoever has it (ADR-0066). */
export function BringPage({ project }: { project: Account }) {
  const [timeZone, setTimeZone] = useState(
    () => Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC",
  );
  const [leaveOut, setLeaveOut] = useState<string[]>([]);
  const zone = useDebounced(timeZone.trim(), 400);
  const choices = create(BringChoicesSchema, { timeZone: zone, leaveOut });
  const { data, error, refetch, isPlaceholderData } = useQuery(
    BringService.method.readBringing,
    { projectId: project.id, choices },
    {
      enabled: mayBring(project),
      placeholderData: keepPreviousData,
      refetchInterval: (query) =>
        bringGoesOn(query.state.data)
          ? 2_000
          : compares(query.state.data?.comparison)
            ? 3_000
            : false,
    },
  );
  const upload = useArchive(project.id, refetch);
  if (!mayBring(project)) {
    return (
      <Notice tone="warning">
        Only an owner of the project or somebody who manages it can bring a site here.
      </Notice>
    );
  }
  if (!data) {
    return error ? (
      <Notice tone="danger">{errorMessage(error)}</Notice>
    ) : (
      <p className="text-fg-muted">Loading…</p>
    );
  }
  const settling = isPlaceholderData || zone !== timeZone.trim();
  return (
    <>
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {data.state === BringState.UNSPECIFIED && data.archive?.going ? (
        <Card title="It is given up">
          <Going />
        </Card>
      ) : data.state === BringState.UNSPECIFIED ? (
        <UploadCard project={project} data={data} upload={upload} onChange={refetch} />
      ) : (
        <Now
          project={project}
          data={data}
          choices={choices}
          settling={settling || !!error}
          onChange={refetch}
        >
          {data.lines.some((l) => l.part === MovePart.JOBS) && (
            <div className="max-w-sm">
              <Field
                label="Time zone of your jobs"
                hint="That of your old host. The backup does not always say it."
                value={timeZone}
                onChange={(e) => setTimeZone(e.target.value)}
                list="ik-time-zones"
                autoComplete="off"
                spellCheck={false}
              />
              <TimeZones />
            </div>
          )}
        </Now>
      )}
      {data.state === BringState.OPEN && <DomainsCard projectId={project.id} />}
      {data.refused.length > 0 && <Refused data={data} />}
      {data.report && (
        <Report
          report={data.report}
          title="What came of it"
          broke={data.state === BringState.FAILED}
          from="in the backup"
        />
      )}
      {data.state !== BringState.OPEN && <Compared data={data} />}
      {data.lines.length > 0 && (
        <Lines
          lines={data.lines}
          leaveOut={leaveOut}
          onLeaveOut={data.state === BringState.LOOKED ? setLeaveOut : undefined}
        />
      )}
    </>
  );
}

interface Sending {
  name: string;
  size: number;
  have: number;
  /** Nobody answers just now. */
  away: boolean;
}

/** The upload of an archive, which goes on while somebody looks at another section. */
function useArchive(projectId: string, onChange: () => Promise<unknown>) {
  const transport = useTransport();
  const [sending, setSending] = useState<Sending>();
  const [error, setError] = useState<string>();
  const abort = useRef<AbortController>(undefined);
  useEffect(() => () => abort.current?.abort(), []);
  const active = sending !== undefined;
  useEffect(() => {
    if (!active) return;
    const warn = (e: BeforeUnloadEvent) => e.preventDefault();
    window.addEventListener("beforeunload", warn);
    return () => window.removeEventListener("beforeunload", warn);
  }, [active]);
  return {
    sending,
    error,
    setError,
    async start(file: File) {
      const stop = new AbortController();
      abort.current = stop;
      setError(undefined);
      setSending({ name: file.name, size: file.size, have: 0, away: false });
      try {
        await sendArchive(
          createClient(BringService, transport),
          projectId,
          file,
          (have, away) => setSending({ name: file.name, size: file.size, have, away }),
          stop.signal,
        );
      } catch (e) {
        if (!(e instanceof UploadCancelled)) setError(errorMessage(e));
      }
      await onChange();
      setSending(undefined);
    },
    stop: () => abort.current?.abort(),
  };
}

const code = "font-medium";

function UploadCard({
  project,
  data,
  upload,
  onChange,
}: {
  project: Account;
  data: ReadBringingResponse;
  upload: ReturnType<typeof useArchive>;
  onChange: () => Promise<unknown>;
}) {
  const { archive } = data;
  const s = upload.sending;
  if (s) {
    const pct = Math.floor((s.have * 100) / s.size);
    const progress = `${formatBytes(BigInt(s.have))} of ${formatBytes(BigInt(s.size))}`;
    return (
      <Card title="Your backup is on its way">
        <div className="flex flex-col gap-3">
          <p className="flex flex-wrap justify-between gap-x-4">
            <span className="font-medium break-all">{s.name}</span>
            <span className="text-fg-muted">{progress}</span>
          </p>
          <div
            role="progressbar"
            aria-label={`Uploading ${s.name}`}
            aria-valuemin={0}
            aria-valuemax={100}
            aria-valuenow={pct}
            aria-valuetext={progress}
            className="h-1.5 overflow-hidden rounded-full bg-canvas"
          >
            <div className="h-full bg-primary" style={{ width: `${pct}%` }} />
          </div>
          {s.away && (
            <Notice tone="warning">
              Nobody answers just now. It is tried again by itself for some minutes.
            </Notice>
          )}
          <p className="text-fg-muted">
            Keep this window open. You can look at the other parts of your project meanwhile. If it
            breaks off, choose the same file again, and it goes on from there.
          </p>
          <div>
            <Button onClick={upload.stop}>Pause</Button>
          </div>
        </div>
      </Card>
    );
  }
  if (archive) {
    return (
      <Card title="Your backup is not here whole">
        <div className="flex flex-col items-start gap-4">
          <p>
            {formatBytes(archive.have)} of {formatBytes(archive.size)} are here. Choose{" "}
            <span className="font-medium break-all">{archive.name}</span> again, and the rest comes.
            Otherwise, what is here is deleted on {formatTime(archive.deletedOn)}.
          </p>
          {data.notPossible && <Notice tone="warning">{data.notPossible}</Notice>}
          <Choose most={data.mostBytes} upload={upload} disabled={!!data.notPossible} goesOn />
          <GiveUp project={project} data={data} onChange={onChange} />
        </div>
      </Card>
    );
  }
  const inTheWay = data.inTheWay.length > 0;
  return (
    <>
      <Card
        title="Bring your site here"
        description="From any host with cPanel. All of it comes along: files, databases, mailboxes, addresses, jobs. Your old site goes on, and does not notice."
      >
        <div className="flex flex-col gap-4">
          {data.notPossible && <Notice tone="warning">{data.notPossible}</Notice>}
          {!data.notPossible && inTheWay && (
            <Notice tone="warning" title="This project is not empty">
              It has {listed(data.inTheWay)}. Remove that first, or take another project.
            </Notice>
          )}
          <ol className="flex list-decimal flex-col gap-3 ps-5">
            <li>
              <strong>Have cPanel make a full backup.</strong> Sign in to cPanel at your old host,
              and go to <span className={code}>Files</span>, then{" "}
              <span className={code}>Backup Wizard</span>, <span className={code}>Back Up</span> and{" "}
              <span className={code}>Full Backup</span>. Leave the destination at your home
              directory, and press <span className={code}>Generate Backup</span>. This can take from
              some minutes to an hour.
            </li>
            <li>
              <strong>Download it</strong> from the same page, or from your home folder in cPanel's
              file manager. Its name begins with <code>backup-</code> and ends with{" "}
              <code>.tar.gz</code>. Do not unpack it.
            </li>
            <li>
              <strong>Upload it here</strong>, up to {formatBytes(data.mostBytes)}. Then you see
              what comes along, before anything happens.
              <div className="mt-3">
                <Choose
                  most={data.mostBytes}
                  upload={upload}
                  disabled={!!data.notPossible || inTheWay}
                />
              </div>
            </li>
          </ol>
          <p className="text-fg-muted">
            What changes on your old site afterwards does not come along. Close a shop there before
            you make the backup, so that no order is lost.
          </p>
        </div>
      </Card>
      <Card title="If that does not work there">
        <ul className="flex list-disc flex-col gap-2 ps-5">
          <li>
            Some hosts have turned full backups off, and cPanel cannot make one if your space there
            is nearly full. Ask your old host for a full backup of your account.
          </li>
          <li>
            Is your old host without cPanel? Upload your files under{" "}
            <SectionLink projectId={project.id} section="files">
              Files and access
            </SectionLink>
            , make a database under{" "}
            <SectionLink projectId={project.id} section="databases">
              Databases
            </SectionLink>
            , and fetch the mail of each mailbox under{" "}
            <SectionLink projectId={project.id} section="email">
              Email
            </SectionLink>
            .
          </li>
        </ul>
      </Card>
    </>
  );
}

function listed(x: string[]): string {
  return x.length < 2 ? (x[0] ?? "") : `${x.slice(0, -1).join(", ")} and ${x.at(-1)}`;
}

/** Chooses the file, and begins at once. */
function Choose({
  most,
  upload,
  disabled,
  goesOn = false,
}: {
  most: bigint;
  upload: ReturnType<typeof useArchive>;
  disabled: boolean;
  goesOn?: boolean;
}) {
  const input = useRef<HTMLInputElement>(null);
  function chosen(file: File | undefined) {
    if (!file) return;
    const problem = checkArchive(file, most);
    if (problem) upload.setError(problem);
    else void upload.start(file);
  }
  return (
    <div className="flex flex-col items-start gap-3">
      <input
        ref={input}
        type="file"
        accept=".gz,.tgz,.tar"
        aria-label="Your backup"
        className="sr-only"
        tabIndex={-1}
        disabled={disabled}
        onChange={(e) => {
          chosen(e.target.files?.[0]);
          e.target.value = "";
        }}
      />
      <Button variant="primary" disabled={disabled} onClick={() => input.current?.click()}>
        <Upload aria-hidden size={16} />
        {goesOn ? "Choose it again" : "Choose the backup"}
      </Button>
      {upload.error && <Notice tone="danger">{upload.error}</Notice>}
    </div>
  );
}

/** What goes on with the archive, and what can be done now. */
function Now({
  project,
  data,
  choices,
  settling,
  onChange,
  children,
}: {
  project: Account;
  data: ReadBringingResponse;
  choices: BringChoices;
  settling: boolean;
  onChange: () => Promise<unknown>;
  children?: ReactNode;
}) {
  const client = createClient(BringService, useTransport());
  const { busy, error, run } = useAction(onChange);
  const projectId = project.id;
  const wrong = error && <Notice tone="danger">{error}</Notice>;
  const giveUp = <GiveUp project={project} data={data} onChange={onChange} />;
  const sites = (
    <SectionLink projectId={projectId} section="sites">
      your sites
    </SectionLink>
  );
  switch (data.state) {
    case BringState.LOOKED:
      return (
        <Card
          title={`What becomes of ${data.domain || data.accountName}`}
          description="The list below says it for each part. Nothing has happened yet."
        >
          <div className="flex flex-col items-start gap-4">
            {children}
            {data.notPossible && <Notice tone="warning">{data.notPossible}</Notice>}
            {data.inTheWay.length > 0 && (
              <Notice tone="warning" title="This project is not empty any more">
                It has {listed(data.inTheWay)}. Remove that first.
              </Notice>
            )}
            {data.undecided && (
              <Notice tone="warning">
                Something is still to be decided: look for the word Decide in the list.
              </Notice>
            )}
            <p>
              What is in this project now is deleted first: its site, and all its files. Then your
              account comes. Your sites stay closed to visitors, and your jobs stopped, until you
              say so.
            </p>
            {wrong}
            <div className="flex flex-wrap gap-2">
              <Button
                variant="primary"
                disabled={
                  settling || data.undecided || !!data.notPossible || data.inTheWay.length > 0
                }
                busy={busy === "fill"}
                onClick={() => run("fill", () => client.fillProject({ projectId, choices }))}
              >
                Bring it here
              </Button>
              {giveUp}
            </div>
          </div>
        </Card>
      );
    case BringState.UNUSABLE:
      return (
        <Card title="This file cannot be used">
          <div className="flex flex-col items-start gap-3">
            <Notice tone="danger">{data.problem}</Notice>
            <p>
              Look whether it is the full backup from cPanel, and whether it was downloaded whole.
              Delete it here, and upload another.
            </p>
            {giveUp}
          </div>
        </Card>
      );
    case BringState.FAILED:
      return (
        <Card title="It broke off">
          <div className="flex flex-col items-start gap-3">
            <Notice tone="danger">{data.problem}</Notice>
            <p>
              Your old host still has everything. If you try it again, your project is emptied and
              filled anew.
            </p>
            {wrong}
            <div className="flex flex-wrap gap-2">
              <Button
                variant="primary"
                busy={busy === "again"}
                onClick={() => run("again", () => client.fillAgain({ projectId }))}
              >
                Try it again
              </Button>
              {giveUp}
            </div>
          </div>
        </Card>
      );
    case BringState.FILLED:
      return (
        <Card title="Your site is here, and nobody else sees it">
          <div className="flex flex-col items-start gap-3">
            <ol className="flex list-decimal flex-col gap-2 ps-5">
              <li>
                Look at {sites}: each has a link with which only you see it. Sign in to them, and
                try what matters to you.
              </li>
              <li>
                Then go live. This opens your sites to visitors, and starts your jobs here. End
                those at your old host, or they run twice.
              </li>
              <li>After that, this page says what to change for your domain.</li>
            </ol>
            {wrong}
            <div className="flex flex-wrap gap-2">
              <Button
                variant="primary"
                busy={busy === "open"}
                onClick={() => run("open", () => client.openProject({ projectId }))}
              >
                Go live
              </Button>
              {giveUp}
            </div>
          </div>
        </Card>
      );
    case BringState.OPEN:
      return (
        <Card title="Your site is live here">
          <div className="flex flex-col items-start gap-3">
            <p>
              Since {formatTime(data.openedAt)}, {sites} are open, and your jobs run.
            </p>
            {data.archive?.going && <Going />}
            {data.archive && !data.archive.going && (
              <>
                <p className="text-fg-muted">
                  Your backup has your passwords in it. It is deleted here on{" "}
                  {formatTime(data.archive.deletedOn)}, or now if you like.
                </p>
                {wrong}
                <Button
                  busy={busy === "delete"}
                  onClick={() => run("delete", () => client.giveUpBringing({ projectId }))}
                >
                  Delete the backup now
                </Button>
              </>
            )}
          </div>
        </Card>
      );
    default:
      return (
        <Card title={data.state === BringState.EMPTYING ? "It is given up" : "It is on its way"}>
          <div className="flex flex-col items-start gap-3">
            <div role="status" className="flex items-start gap-3">
              <Spinner />
              <p>{bringWords(data)}</p>
            </div>
            <p className="text-fg-muted">
              You can close this page: it goes on.
              {data.state === BringState.FILLING && " You get an email once it is done."}
            </p>
            {wrong}
            {data.state !== BringState.EMPTYING && giveUp}
          </div>
        </Card>
      );
  }
}

/** Its server deletes the backup, which takes a moment, or longer if the server is away. */
function Going() {
  return (
    <div role="status" className="flex items-start gap-3">
      <Spinner />
      <p>Your backup is being deleted here.</p>
    </div>
  );
}

/** Asks before what came is deleted. */
function GiveUp({
  project,
  data,
  onChange,
}: {
  project: Account;
  data: ReadBringingResponse;
  onChange: () => Promise<unknown>;
}) {
  const client = createClient(BringService, useTransport());
  const { busy, error, run } = useAction(onChange);
  const [asking, setAsking] = useState(false);
  const filled =
    data.state === BringState.FILLING ||
    data.state === BringState.FAILED ||
    data.state === BringState.FILLED;
  return (
    <Dialog
      title={filled ? "Empty the project again?" : "Delete the backup here?"}
      description={
        filled
          ? `All that came into ${project.name} is deleted, and the backup, too. Then the project is as it was in the beginning. Your old host does not notice.`
          : "Your project stays as it is. You can upload a backup again."
      }
      open={asking}
      onOpenChange={setAsking}
      trigger={<Button>{filled ? "Give it up" : "Delete the backup"}</Button>}
      footer={
        <>
          <DialogClose asChild>
            <Button>{filled ? "Go on with it" : "Keep it"}</Button>
          </DialogClose>
          <Button
            variant="danger"
            busy={busy === "giveUp"}
            onClick={async () => {
              if (await run("giveUp", () => client.giveUpBringing({ projectId: project.id }))) {
                setAsking(false);
              }
            }}
          >
            {filled ? `Empty ${project.name}` : "Delete it"}
          </Button>
        </>
      }
    >
      {error && <Notice tone="danger">{error}</Notice>}
    </Dialog>
  );
}

/** What was on the list, and did not come after all. */
function Refused({ data }: { data: ReadBringingResponse }) {
  return (
    <Card title="What did not come after all">
      <ul aria-label="What did not come after all" className="divide-y divide-line">
        {data.refused.map((c) => (
          <li key={`${c.part}/${c.name}`} className="py-2 break-words">
            <span className="font-medium">{c.name}</span>{" "}
            <span className="text-fg-muted">{c.text}</span>
            <span className="block text-xs text-fg-muted">{partName(c.part)}</span>
          </li>
        ))}
      </ul>
    </Card>
  );
}

/** How the sites here compare with those at the old host. */
function Compared({ data }: { data: ReadBringingResponse }) {
  const c = data.comparison;
  if (!c) return null;
  const { label, tone } = describeComparison(c.word);
  return (
    <Card
      title="Your old site and this one"
      description="Innkeeper opens the first page of each site and some that it links to, at your old host and here."
      actions={data.comparedSites.length > 0 && <Badge tone={tone}>{label}</Badge>}
    >
      {compares(c) ? (
        <div role="status" className="flex items-start gap-3">
          <Spinner />
          <p>They are being compared, as soon as your sites are there.</p>
        </div>
      ) : c.problem ? (
        <p>They could not be compared. {c.problem}</p>
      ) : (
        <ComparedSites sites={data.comparedSites} />
      )}
    </Card>
  );
}

/** What has to change for each domain, until all lead here. */
function DomainsCard({ projectId }: { projectId: string }) {
  const client = createClient(BringService, useTransport());
  const { data, error, isPending, refetch } = useQuery(
    BringService.method.listBroughtDomains,
    { projectId },
    { refetchOnWindowFocus: false, retry: false },
  );
  // Whoever has just changed something does not wait for the next look.
  const { busy, error: again, run } = useAction(refetch);
  const domains = data?.domains ?? [];
  const here = (d: BroughtDomain) =>
    d.web === DomainPlace.HERE && (!d.hasMail || d.mail === DomainPlace.HERE);
  return (
    <Card
      title="Let your domains lead here"
      description="Until then, visitors and mail go to your old host."
      actions={
        <Button
          size="sm"
          busy={busy === "look"}
          disabled={isPending}
          onClick={() => run("look", () => client.listBroughtDomains({ projectId, again: true }))}
        >
          Look again
        </Button>
      }
    >
      <div className="flex flex-col gap-4">
        {isPending && (
          <div role="status" className="flex items-start gap-3">
            <Spinner />
            <p>We look where they lead now.</p>
          </div>
        )}
        {(error || again) && (
          <Notice tone="danger">{again ?? (error ? errorMessage(error) : "")}</Notice>
        )}
        {domains.length > 0 && domains.every(here) && (
          <Notice tone="success" title="All of them lead here">
            Keep your old hosting for some days more, until everybody knows. If your domain is
            registered there, too, move it before you end the contract.
          </Notice>
        )}
        {domains.length > 0 && (
          <ul aria-label="Your domains" className="divide-y divide-line">
            {domains.map((d) => (
              <DomainRow
                key={d.name}
                domain={d}
                servers={data?.ourNameServers ?? []}
                done={here(d)}
              />
            ))}
          </ul>
        )}
        {domains.some((d) => !here(d)) && (
          <p className="text-fg-muted">
            It takes from some minutes to a day until everybody notices a change. Your old site
            answers those who do not know yet, so leave it on for some days.
          </p>
        )}
      </div>
    </Card>
  );
}

function DomainRow({
  domain: d,
  servers,
  done,
}: {
  domain: BroughtDomain;
  servers: string[];
  done: boolean;
}) {
  const web = placeWords(d.web);
  const mail = placeWords(d.mail);
  const ours = d.zoneHere && d.servers !== DomainPlace.HERE && servers.length > 0;
  return (
    <li className="flex flex-col gap-3 py-4 first:pt-0 last:pb-0">
      <div className="flex flex-wrap items-center gap-x-4 gap-y-1">
        <span className="font-semibold break-all">{d.name}</span>
        <span className="flex items-center gap-2">
          Visitors <Badge tone={web.tone}>{web.label}</Badge>
        </span>
        {d.hasMail && (
          <span className="flex items-center gap-2">
            Mail <Badge tone={mail.tone}>{mail.label}</Badge>
          </span>
        )}
      </div>
      {!done && ours && (
        <section aria-label={`Name servers for ${d.name}`} className="flex flex-col gap-2">
          <p>
            The simplest way: where you registered the domain, enter these name servers in place of
            those that are there. All its records are here already.
          </p>
          {servers.map((s, i) => (
            <CopyField key={s} label={`Name server ${i + 1} for ${d.name}`} value={s} />
          ))}
        </section>
      )}
      {!done && d.records.length > 0 && <Records domain={d} instead={ours} />}
      {!done && !ours && d.records.length === 0 && d.servers !== DomainPlace.HERE && (
        <p>
          We could not read its records just now. Look again later, or see the section Sites for
          what each address needs.
        </p>
      )}
    </li>
  );
}

function Records({ domain: d, instead }: { domain: BroughtDomain; instead: boolean }) {
  const where = d.nameServers.length > 0 ? ` (its name servers are ${listed(d.nameServers)})` : "";
  const table = (
    <ul aria-label={`Records of ${d.name}`} className="divide-y divide-line">
      {d.records.map((r) => (
        <RecordRow key={`${r.type}/${r.name}/${r.before}`} record={r} />
      ))}
    </ul>
  );
  if (instead) {
    return (
      <details>
        <summary className="cursor-pointer font-medium">
          Or change these records where its DNS is now
        </summary>
        <div className="mt-2">{table}</div>
      </details>
    );
  }
  return (
    <div>
      <p>
        Change these records where the DNS of the domain is{where}, and leave all others as they
        are:
      </p>
      {table}
    </div>
  );
}

function RecordRow({ record: r }: { record: BroughtRecord }) {
  return (
    <li className="flex flex-col gap-1 py-2">
      <p>
        <span className="font-medium">{r.type}</span> of{" "}
        <span className="font-medium wrap-anywhere">{r.name}</span>{" "}
        <span className="text-fg-muted wrap-anywhere">
          {r.before ? `is now ${r.before}` : "is not there yet"}
        </span>
      </p>
      {r.after ? (
        <CopyField label={`New value of ${r.type} ${r.name}`} value={r.after} />
      ) : (
        <p>Delete it.</p>
      )}
    </li>
  );
}
