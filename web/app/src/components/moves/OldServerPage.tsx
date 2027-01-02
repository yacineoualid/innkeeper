// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  type GetOldServerResponse,
  type OldServer,
  OldServerService,
  OldServerTrouble,
  PlanService,
} from "@innkeeper/api";
import {
  Badge,
  Button,
  Card,
  Dialog,
  Field,
  Menu,
  MenuItem,
  Notice,
  OnLamp,
  PageHead,
  Rule,
  Rules,
  SelectField,
  Skeleton,
  Spinner,
  Switch,
  Tally,
  textLink,
  Under,
} from "@innkeeper/ui";
import { Link, useNavigate } from "@tanstack/react-router";
import { ChevronDown } from "lucide-react";
import { type FormEvent, useId, useState } from "react";
import { compares } from "../../lib/comparisons.ts";
import { errorMessage } from "../../lib/errors.ts";
import { capital, formatTime, inWords } from "../../lib/format.ts";
import { formatBytes } from "../../lib/nodes.ts";
import {
  canCome,
  countGroups,
  describeOldServer,
  groupOf,
  groups,
  oldServerGoesOn,
  packageWords,
  switches,
  under,
} from "../../lib/oldServers.ts";
import { canSwitch } from "../../lib/switches.ts";
import { useAction } from "../domains/useAction.ts";
import { CopyField } from "../panel/CopyField.tsx";
import { useHasPlans } from "../plans/PlanChoice.tsx";
import { HowItWent } from "./HowItWent.tsx";
import { Bring, OldAccounts, useManyAccounts } from "./OldAccounts.tsx";
import { OldResellers } from "./OldResellers.tsx";
import { nobodyNeeds, StillNeeded, SwitchesHeld } from "./StillNeeded.tsx";
import { SwitchDialog } from "./SwitchDialog.tsx";

const back = <Link to="/console/moves">Moves</Link>;

/** An old server: where its accounts are on their way here, and how that goes on (ADR-0063, ADR-0085). */
export function OldServerPage({ id }: { id: string }) {
  const { data, error, refetch } = useQuery(
    OldServerService.method.getOldServer,
    { id },
    {
      refetchInterval: (query) =>
        oldServerGoesOn(query.state.data?.server) || switches(query.state.data?.accounts)
          ? 2_000
          : query.state.data?.accounts.some((a) => compares(a.move?.comparison))
            ? 5_000
            : 30_000,
    },
  );
  if (!data?.server) {
    return error ? (
      <Notice tone="danger">{errorMessage(error)}</Notice>
    ) : (
      <Skeleton className="h-96" />
    );
  }
  return <Connected data={data} error={error ? errorMessage(error) : ""} onChange={refetch} />;
}

/** How it stands with all of them, in a sentence. */
function summary(data: GetOldServerResponse, s: OldServer): string {
  const all = data.accounts.length;
  if (all === 0) return [s.panel, s.system].filter(Boolean).join(" on ");
  const n = countGroups(data.accounts);
  const here = n.live + n.ready + n.here;
  const what = `${all.toLocaleString("en")} ${all === 1 ? "account" : "accounts"} of ${s.panel || "cPanel"}.`;
  if (here === 0) return `${what} None of them is here yet, and nothing changes there.`;
  if (n.live === 0)
    return `${what} ${capital(inWords(here))} ${here === 1 ? "is" : "are"} here, and nothing changed there.`;
  return n.live === all
    ? `${what} All of them are live here.`
    : `${what} ${capital(inWords(n.live))} ${n.live === 1 ? "is" : "are"} live here.`;
}

function Connected({
  data,
  error,
  onChange,
}: {
  data: GetOldServerResponse;
  error: string;
  onChange: () => Promise<unknown>;
}) {
  const s = data.server as OldServer;
  const client = createClient(OldServerService, useTransport());
  const { busy, error: failed, run } = useAction(onChange);
  const many = useManyAccounts(data, onChange);
  const [asked, setAsked] = useState<"report" | "forget">();
  const { label, tone } = describeOldServer(s);
  const n = countGroups(data.accounts);
  const some = data.accounts.length > 0;
  // That it can go is the first thing to say, and until then the accounts are.
  const done = nobodyNeeds(data.need);
  const come = data.accounts.filter((a) => !a.move && canCome(a));
  const ready = data.accounts.filter((a) => groupOf(a) === "ready" && canSwitch(a.move));
  return (
    <>
      <PageHead
        title={s.host}
        back={back}
        status={tone !== "success" && <Badge tone={tone}>{label}</Badge>}
        actions={
          s.confirmedAt && (
            <>
              <Menu
                align="end"
                trigger={
                  <Button size="md">
                    More
                    <ChevronDown aria-hidden size={16} />
                  </Button>
                }
              >
                <MenuItem
                  disabled={s.looking || busy !== ""}
                  onSelect={() => void run("look", () => client.lookAtOldServer({ id: s.id }))}
                >
                  Look again what is there
                </MenuItem>
                {data.accounts.some((a) => a.move) && (
                  <MenuItem onSelect={() => setAsked("report")}>
                    How it went, without names…
                  </MenuItem>
                )}
                <MenuItem danger onSelect={() => setAsked("forget")}>
                  Forget this server…
                </MenuItem>
              </Menu>
              {come.length > 0 && (
                <Bring
                  accounts={come}
                  data={data}
                  busy={many.busy === "bring"}
                  onBring={(what) => many.bring(come, what)}
                  trigger={
                    <Button size="md" variant={ready.length > 0 ? "secondary" : "primary"}>
                      Bring {come.length === 1 ? "the last one" : `all ${come.length}`}…
                    </Button>
                  }
                />
              )}
              {ready.length > 0 && (
                <SwitchDialog
                  moves={ready.flatMap((a) => (a.move ? [a.move] : []))}
                  host={s.host}
                  busy={many.busy === "switch"}
                  error={many.busy === "" ? many.error : undefined}
                  tonight
                  onSwitch={(what) => many.switch(ready, what)}
                  trigger={
                    <Button size="md" variant="primary">
                      Switch {ready.length} over…
                    </Button>
                  }
                />
              )}
            </>
          )
        }
      >
        {summary(data, s)}
      </PageHead>
      {error && <Notice tone="danger">{error}</Notice>}
      {failed && <Notice tone="danger">{failed}</Notice>}
      {many.says}
      {s.confirmedAt ? (
        <Trouble server={s} onChange={onChange} />
      ) : (
        <Steps server={s} onChange={onChange} />
      )}
      {s.switchesHeld && <SwitchesHeld id={s.id} onChange={onChange} />}
      {s.looking && (
        <div role="status" className="flex items-start gap-3">
          <Spinner />
          <p>
            Innkeeper asks for the accounts, their sizes and their packages. With many accounts,
            that takes some minutes.
          </p>
        </div>
      )}
      {data.notes.length > 0 && (
        <Notice tone="warning" title="Not everything could be read">
          <ul className="list-disc ps-5">
            {data.notes.map((text) => (
              <li key={text} className="break-words">
                {text}
              </li>
            ))}
          </ul>
        </Notice>
      )}
      {some && (
        <>
          <Undecided data={data} onChange={onChange} />
          <Tally
            label="Where they are on their way"
            all={groups
              .filter((g) => n[g.id] > 0)
              .map((g) => ({ id: g.id, name: g.name, n: n[g.id], tone: g.tone }))}
          />
          {done && <StillNeeded data={data} onChange={onChange} />}
          <OldAccounts data={data} many={many} />
          {!done && <StillNeeded data={data} onChange={onChange} />}
          <OldResellers data={data} />
        </>
      )}
      {s.confirmedAt && <HowTheyCome data={data} onChange={onChange} />}
      <Dialog
        open={asked === "report"}
        onOpenChange={() => setAsked(undefined)}
        title="How it went, without names"
        footer={<Button onClick={() => setAsked(undefined)}>Done</Button>}
      >
        <HowItWent
          bare
          what="no domains, no addresses"
          write={() => client.saveOldServerReport({ id: s.id })}
        />
      </Dialog>
      <Forget
        server={s}
        led={data.need && !nobodyNeeds(data.need) ? data.need.led : 0}
        asking={asked === "forget"}
        onClose={() => setAsked(undefined)}
        onChange={onChange}
      />
      {!s.confirmedAt && (
        <div>
          <Button onClick={() => setAsked("forget")}>Forget this server…</Button>
        </div>
      )}
    </>
  );
}

const hostKeyFiles: Record<string, string> = { ED25519: "ed25519", ECDSA: "ecdsa", RSA: "rsa" };

/** What somebody does once: a line there, and a look at a fingerprint. */
function Steps({ server: s, onChange }: { server: OldServer; onChange: () => Promise<unknown> }) {
  const client = createClient(OldServerService, useTransport());
  const { busy, error, run } = useAction(onChange);
  return (
    <Card
      title="Two steps to connect it"
      description="Sign in on the old server as root for both, such as over SSH."
    >
      <ol className="flex list-decimal flex-col gap-6 ps-5">
        <li>
          <div className="flex flex-col gap-2">
            <p className="font-medium">Let the key in that was made for this server</p>
            <p className="text-fg-muted">
              Add this line at the end of <code>/root/.ssh/authorized_keys</code>. The key works for
              commands alone, never leaves {s.nodeName}, and is of no use once you take the line out
              again.
            </p>
            <CopyField label="Line for authorized_keys" value={s.keyLine} />
          </div>
        </li>
        <li>
          <div className="flex flex-col gap-2">
            <p className="font-medium">Compare who answers</p>
            {s.fingerprint ? (
              <>
                <p className="text-fg-muted">
                  This is the fingerprint of the server that answers. Look on the old server whether
                  it is the same, with this command.
                </p>
                <CopyField
                  label="Command for the fingerprint"
                  value={`ssh-keygen -lf /etc/ssh/ssh_host_${hostKeyFiles[s.keyKind] ?? "ed25519"}_key.pub`}
                />
                <p>
                  <span className="text-fg-muted">{s.keyKind}</span>{" "}
                  <code className="font-semibold break-all">{s.fingerprint}</code>
                </p>
                <div className="flex flex-wrap items-center gap-2">
                  <Button
                    variant="primary"
                    busy={busy === "confirm"}
                    onClick={() =>
                      run("confirm", () =>
                        client.confirmOldServer({ id: s.id, fingerprint: s.fingerprint }),
                      )
                    }
                  >
                    It is the same: go on
                  </Button>
                </div>
              </>
            ) : (
              <p className="text-fg-muted">It has not answered yet.</p>
            )}
          </div>
        </li>
      </ol>
      <div className="mt-4 flex flex-col items-start gap-3">
        {s.problem && <Notice tone="danger">{s.problem}</Notice>}
        {s.trouble !== OldServerTrouble.UNSPECIFIED && (
          <Button
            busy={busy === "meet"}
            onClick={() => run("meet", () => client.meetOldServer({ id: s.id }))}
          >
            Ask it again
          </Button>
        )}
        {error && <Notice tone="danger">{error}</Notice>}
      </div>
    </Card>
  );
}

const help: Partial<Record<OldServerTrouble, string>> = {
  [OldServerTrouble.AWAY]:
    "Accounts that wait are tried again by themselves every five minutes. Look whether the server runs, and whether its firewall lets us in on this port.",
  [OldServerTrouble.OTHER]:
    "Either its key was renewed, such as with a new system, or somebody else answers in its place. Ask your provider if you did not do that yourself.",
  [OldServerTrouble.NOT_LET_IN]:
    "The line for the key is not in its place, or we come from another address than the one in it.",
  [OldServerTrouble.NO_PANEL]: "Innkeeper knows how to ask cPanel, and no other panel yet.",
};

/** What is wrong with a server that was connected, and what to do. */
function Trouble({ server: s, onChange }: { server: OldServer; onChange: () => Promise<unknown> }) {
  const client = createClient(OldServerService, useTransport());
  const { busy, error, run } = useAction(onChange);
  if (!s.problem && !error) return null;
  const another = s.trouble === OldServerTrouble.OTHER;
  return (
    <div className="flex flex-col items-start gap-3">
      {s.problem && (
        <Notice
          tone={s.trouble === OldServerTrouble.NO_ROOM || !s.trouble ? "warning" : "danger"}
          title={s.problem}
        >
          {help[s.trouble]}
        </Notice>
      )}
      {s.trouble === OldServerTrouble.NOT_LET_IN && (
        <div className="w-full">
          <CopyField
            label="Line for authorized_keys"
            caption="The line for /root/.ssh/authorized_keys"
            value={s.keyLine}
          />
        </div>
      )}
      {(another || s.trouble === OldServerTrouble.NOT_LET_IN) && (
        <Button
          busy={busy === "meet"}
          onClick={() =>
            run("meet", async () => {
              await client.meetOldServer({ id: s.id });
              if (!another) await client.lookAtOldServer({ id: s.id });
            })
          }
        >
          {another ? "Compare its key again" : "Try it again"}
        </Button>
      )}
      {error && <Notice tone="danger">{error}</Notice>}
    </div>
  );
}

const none = "-";

const openPackages = (data: GetOldServerResponse) =>
  data.packages.filter((p) => !p.planId && !p.withoutPlan);

/** Nothing can come before somebody has said what the packages become. So that is on the lamp. */
function Undecided({
  data,
  onChange,
}: {
  data: GetOldServerResponse;
  onChange: () => Promise<unknown>;
}) {
  const client = createClient(OldServerService, useTransport());
  const { busy, error, run } = useAction(onChange);
  const hasPlans = useHasPlans();
  const id = data.server?.id ?? "";
  const open = openPackages(data);
  if (open.length === 0) return null;
  if (!hasPlans) {
    // A personal server has no plans: there is nothing to choose.
    return (
      <OnLamp title="What the accounts may have">
        <p>This installation has no plans, so the accounts get the usual limits of a project.</p>
        <div className="flex flex-col items-start gap-3">
          <Button
            variant="primary"
            busy={busy === "none"}
            onClick={() =>
              run("none", async () => {
                for (const p of open) await client.choosePlan({ id, package: p.name });
              })
            }
          >
            That is fine
          </Button>
          {error && <Notice tone="danger">{error}</Notice>}
        </div>
      </OnLamp>
    );
  }
  return (
    <OnLamp
      title={
        open.length === 1
          ? `Which plan do the accounts of ${open[0]?.name} get?`
          : `Which plans do the accounts of ${inWords(open.length).toLowerCase()} packages get?`
      }
    >
      <p>
        Say it once for each, and then they can come. cPanel knows no limits for memory and
        processors: a plan that is made here gets the usual ones, and you can change them later.
      </p>
      <Packages data={data} onChange={onChange} lit />
    </OnLamp>
  );
}

/** Which plan the accounts of each package get. */
function Packages({
  data,
  onChange,
  lit = false,
}: {
  data: GetOldServerResponse;
  onChange: () => Promise<unknown>;
  /** On the lamp, there are only those that nobody has decided yet. */
  lit?: boolean;
}) {
  const client = createClient(OldServerService, useTransport());
  const { busy, error, run } = useAction(onChange);
  const plans = useQuery(PlanService.method.listPlans);
  const id = data.server?.id ?? "";
  const open = openPackages(data);
  return (
    <div className="flex flex-col gap-3">
      {error && <Notice tone="danger">{error}</Notice>}
      <ul aria-label="Packages" className={lit ? "rounded-lg bg-surface px-4 text-fg" : ""}>
        {(lit ? open : data.packages).map((p) => (
          <li
            key={p.name}
            className="grid items-center gap-x-4 gap-y-2 border-t border-line py-3 first:border-0 sm:grid-cols-[1fr_16rem]"
          >
            <div className="min-w-0 text-sm">
              <p className="font-medium break-words">{p.name}</p>
              <p className="text-fg-muted">
                {p.accounts} {p.accounts === 1 ? "account" : "accounts"} · {packageWords(p)}
              </p>
            </div>
            <SelectField
              label={`Plan for ${p.name}`}
              value={p.planId || (p.withoutPlan ? none : "")}
              disabled={busy !== ""}
              onChange={(e) => {
                const planId = e.target.value === none ? "" : e.target.value;
                void run(p.name, () => client.choosePlan({ id, package: p.name, planId }));
              }}
            >
              <option value="" disabled>
                Choose a plan
              </option>
              {plans.data?.plans.map((x) => (
                <option key={x.id} value={x.id}>
                  {x.name}
                </option>
              ))}
              <option value={none}>No plan: the usual limits</option>
            </SelectField>
          </li>
        ))}
      </ul>
      {lit && open.length > 0 && (
        <div>
          <Button
            variant="primary"
            busy={busy === "make"}
            onClick={() =>
              run("make", async () => {
                await client.makePlans({ id, packages: open.map((p) => p.name) });
                await plans.refetch();
              })
            }
          >
            {open.length === 1 ? `Make a plan for ${open[0]?.name}` : `Make ${open.length} plans`}
          </Button>
        </div>
      )}
    </div>
  );
}

/** What was said once about how they come, each in a sentence. */
function HowTheyCome({
  data,
  onChange,
}: {
  data: GetOldServerResponse;
  onChange: () => Promise<unknown>;
}) {
  const s = data.server as OldServer;
  const client = createClient(OldServerService, useTransport());
  const { busy, error, run } = useAction(onChange);
  const hasPlans = useHasPlans();
  const [packages, setPackages] = useState(false);
  const now = {
    id: s.id,
    atOnce: s.atOnce,
    megabytesPerSecond: s.megabytesPerSecond,
    paused: s.paused,
    nightly: s.nightly,
  };
  const some = data.accounts.length > 0;
  return (
    <section aria-labelledby="how-they-come" className="flex flex-col gap-2.5">
      <h2 id="how-they-come" className="text-xl font-semibold">
        How they come
      </h2>
      <Under>
        <Rules label="How they come">
          {some && (
            <AtOnce
              server={s}
              onSave={(to) => client.changeOldServer({ ...now, ...to })}
              onChange={onChange}
            />
          )}
          {some && (
            <Rule
              name="Whether anything begins"
              holds={s.paused ? "Nothing new begins" : "They come one after the other"}
              action={
                <Button
                  variant={s.paused ? "primary" : "secondary"}
                  busy={busy === "pause"}
                  onClick={() =>
                    void run("pause", () => client.changeOldServer({ ...now, paused: !s.paused }))
                  }
                >
                  {s.paused ? "Let it go on" : "Pause"}
                </Button>
              }
            >
              {s.paused
                ? under(s) > 0
                  ? "What is under way ends."
                  : "Until you let it go on."
                : "As you put them into the queue."}
            </Rule>
          )}
          {some && (
            <Rule
              name="Each night"
              holds={s.nightly ? "What has changed there is fetched" : "Nothing is fetched"}
              action={
                <Switch
                  label="Fetch what has changed each night"
                  hideLabel
                  checked={s.nightly}
                  disabled={busy !== ""}
                  onChange={(nightly) =>
                    void run("nightly", () => client.changeOldServer({ ...now, nightly }))
                  }
                />
              }
            >
              Between 1 and 5 o'clock, for all projects from here that are not live yet. Their files
              and databases become what they are over there.
            </Rule>
          )}
          {hasPlans && data.packages.length > 0 && (
            <Rule
              name="Packages become plans"
              holds={
                openPackages(data).length > 0
                  ? `${capital(inWords(openPackages(data).length))} of ${data.packages.length} ${openPackages(data).length === 1 ? "is" : "are"} not decided`
                  : data.packages.length === 1
                    ? "One package, and it is decided"
                    : `${capital(inWords(data.packages.length))} packages, all decided`
              }
              action={<Button onClick={() => setPackages(true)}>Show them…</Button>}
            >
              <Dialog
                open={packages}
                onOpenChange={setPackages}
                title="Packages become plans"
                description="Say once for each package which plan its accounts get."
                footer={<Button onClick={() => setPackages(false)}>Done</Button>}
              >
                <Packages data={data} onChange={onChange} />
              </Dialog>
              Which plan the accounts of each package get.{" "}
              <Link to="/console/plans" className={textLink}>
                Your plans
              </Link>
            </Rule>
          )}
          <Rule
            name="What is there"
            holds={
              s.lookedAt
                ? `${s.accounts.toLocaleString("en")} ${s.accounts === 1 ? "account" : "accounts"}, as of ${formatTime(s.lookedAt)}`
                : "Nobody has looked yet"
            }
            action={
              <Button
                busy={busy === "look"}
                disabled={s.looking}
                onClick={() => void run("look", () => client.lookAtOldServer({ id: s.id }))}
              >
                Look again
              </Button>
            }
          >
            {[
              s.software,
              data.spaces.length > 0 &&
                `Over there, ${data.spaces.map((x) => `${formatBytes(x.freeBytes)} are free in ${x.folder}`).join(", ")}. An account is packed there without its files, so little of that is needed.`,
              data.roomBytes !== undefined &&
                `On ${s.nodeName}, where they come to, projects can take ${formatBytes(data.roomBytes)} more.`,
            ]
              .filter(Boolean)
              .join(" · ")}
          </Rule>
        </Rules>
      </Under>
      {error && <Notice tone="danger">{error}</Notice>}
    </section>
  );
}

/** How many come at once, and how fast. */
function AtOnce({
  server: s,
  onSave,
  onChange,
}: {
  server: OldServer;
  onSave: (to: { atOnce: number; megabytesPerSecond: number }) => Promise<unknown>;
  onChange: () => Promise<unknown>;
}) {
  const { busy, error, run } = useAction(onChange);
  const form = useId();
  const [open, setOpen] = useState(false);
  const [atOnce, setAtOnce] = useState(String(s.atOnce));
  const [speed, setSpeed] = useState(s.megabytesPerSecond > 0 ? String(s.megabytesPerSecond) : "");
  async function save(e: FormEvent) {
    e.preventDefault();
    const ok = await run("save", () =>
      onSave({ atOnce: Number(atOnce), megabytesPerSecond: Number(speed) || 0 }),
    );
    if (ok) setOpen(false);
  }
  return (
    <Rule
      name="How many at once, and how fast"
      holds={`${capital(inWords(s.atOnce))} at once, ${s.megabytesPerSecond > 0 ? `with at most ${s.megabytesPerSecond} MB a second for all together` : "as fast as it goes"}`}
      action={
        <Button aria-label="Change… How many at once" onClick={() => setOpen(true)}>
          Change…
        </Button>
      }
    >
      The old server has sites to serve meanwhile: what runs there for this has the lowest priority.
      <Dialog
        open={open}
        onOpenChange={(now) => busy === "" && setOpen(now)}
        title="How many at once, and how fast"
        footer={
          <>
            <Button disabled={busy !== ""} onClick={() => setOpen(false)}>
              Cancel
            </Button>
            <Button type="submit" form={form} variant="primary" busy={busy !== ""}>
              Save
            </Button>
          </>
        }
      >
        <form
          id={form}
          aria-label="How many at once, and how fast"
          onSubmit={save}
          className="flex flex-col gap-4"
        >
          <SelectField
            label="Accounts at once"
            value={atOnce}
            onChange={(e) => setAtOnce(e.target.value)}
          >
            {[1, 2, 3, 4, 5].map((n) => (
              <option key={n} value={n}>
                {n}
              </option>
            ))}
          </SelectField>
          <Field
            label="Speed in MB a second, for all together"
            value={speed}
            onChange={(e) => setSpeed(e.target.value.replace(/\D/g, ""))}
            placeholder="as fast as it goes"
            inputMode="numeric"
            autoComplete="off"
          />
          {error && <Notice tone="danger">{error}</Notice>}
        </form>
      </Dialog>
    </Rule>
  );
}

function Forget({
  server: s,
  led,
  asking,
  onClose,
  onChange,
}: {
  server: OldServer;
  /** How many accounts it still leads here, unless nobody needs that any more. */
  led: number;
  asking: boolean;
  onClose: () => void;
  onChange: () => Promise<unknown>;
}) {
  const client = createClient(OldServerService, useTransport());
  const navigate = useNavigate();
  const { busy, error, run } = useAction(onChange);
  return (
    <Dialog
      title={`Forget ${s.host}?`}
      description="The key for it is deleted. Projects that came from there stay, and nothing more is fetched for them. Take the line out of /root/.ssh/authorized_keys over there, too."
      open={asking}
      onOpenChange={(now) => !now && onClose()}
      footer={
        <>
          <Button onClick={onClose}>Keep it</Button>
          <Button
            variant="danger"
            busy={busy === "forget"}
            onClick={() =>
              run(
                "forget",
                () => client.forgetOldServer({ id: s.id }),
                () => navigate({ to: "/console/moves" }),
              )
            }
          >
            Forget it
          </Button>
        </>
      }
    >
      {led > 0 && (
        <Notice tone="warning" title="Somebody still needs it">
          It leads visitors and mail of {led} {led === 1 ? "account" : "accounts"} here, and goes on
          with that. But Innkeeper can go back to it no more, and no longer looks where their
          domains lead.
        </Notice>
      )}
      {error && <Notice tone="danger">{error}</Notice>}
    </Dialog>
  );
}
