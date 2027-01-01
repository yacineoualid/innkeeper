// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  type Account,
  AgainService,
  type CatalogApp,
  CatalogService,
  LimitKind,
  PlanService,
  type Site,
  SiteKind,
  SiteService,
  ZoneService,
} from "@innkeeper/api";
import {
  Button,
  buttonClasses,
  Checkbox,
  type Choice,
  ChoiceGroup,
  Field,
  LitDoor,
  Notice,
  PageHead,
  SelectField,
} from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate } from "@tanstack/react-router";
import {
  ArrowLeftRight,
  ChevronDown,
  CircleAlert,
  CircleCheck,
  FolderOpen,
  Info,
  PenLine,
  ShoppingBag,
} from "lucide-react";
import { type FormEvent, type ReactNode, useId, useRef, useState } from "react";
import {
  addressFor,
  appOf,
  basesOf,
  otherApps,
  type Place,
  type Says,
  saysOfAddress,
  siteNameFor,
  titleFor,
  userFor,
  type Wish,
  wantsWww,
} from "../../../lib/adding.ts";
import { useAsked } from "../../../lib/asked.ts";
import { describeNeeds, shortages, suggestLanguage } from "../../../lib/catalogue.ts";
import { useDebounced } from "../../../lib/debounce.ts";
import { errorMessage } from "../../../lib/errors.ts";
import { diskLeft } from "../../../lib/hosting.ts";
import { projectPath, siteParams } from "../../../lib/projects.ts";
import { isStaff, useCurrentUser } from "../../../lib/session.ts";
import { checkSiteName, domainProof } from "../../../lib/sites.ts";
import { useWide } from "../../../lib/wide.ts";
import { roomFor } from "../../../lib/windows.ts";
import { DomainRefused } from "../DomainRefused.tsx";
import { SectionLink } from "../ProjectNav.tsx";
import {
  AppSelect,
  chosenBackend,
  defaultPhpVersion,
  PhpVersionSelect,
  useBackends,
  usePhpVersions,
  usualFolder,
} from "../SiteStack.tsx";
import { PlanFull } from "./PlanFull.tsx";

/** What the page says of itself: also how long it takes. */
const intro = "Two questions, and it is there in about a minute.";

/**
 * A new site (ADR-0081): what it shall be, and where people find it. What can be worked out stands under "More".
 * wish is what somebody chose elsewhere, such as an app of the catalogue.
 */
export function AddSite({
  project,
  canManage,
  wish,
}: {
  project: Account;
  canManage: boolean;
  wish?: string;
}) {
  const staff = isStaff(useCurrentUser().data);
  const limits = useQuery(PlanService.method.readProjectLimits, { projectId: project.id });
  const sites = useQuery(SiteService.method.listSites, { projectId: project.id });
  // After each site, the page begins anew.
  const [round, setRound] = useState(0);
  const room = roomFor(limits.data?.limits?.limits, LimitKind.SITES);
  // Once the questions are there they stay, whatever is asked again: somebody may have answered some.
  const begun = useRef(false);
  const head = (says: ReactNode) => (
    <PageHead
      title="Add a site"
      back={
        <SectionLink projectId={project.id} section="sites">
          {staff ? "Sites" : "Your sites"}
        </SectionLink>
      }
    >
      {says}
    </PageHead>
  );
  if (!canManage) {
    return (
      <>
        {head(undefined)}
        <Notice tone="warning">Only somebody who manages the project can add a site.</Notice>
      </>
    );
  }
  if (!begun.current && (limits.isPending || sites.isPending)) {
    return (
      <>
        {head(intro)}
        <p className="text-fg-muted">Loading…</p>
      </>
    );
  }
  if (room?.full) {
    return (
      <PlanFull
        project={project}
        room={room}
        limits={limits.data?.limits}
        sites={sites.data?.sites ?? []}
        head={head}
      />
    );
  }
  begun.current = true;
  return (
    <>
      {head(intro)}
      <Questions
        key={`${round} ${wish}`}
        project={project}
        sites={sites.data?.sites ?? []}
        wish={wish}
        staff={staff}
        room={room}
        onMade={() => setRound((n) => n + 1)}
      />
    </>
  );
}

const kinds: Choice<Wish>[] = [
  {
    value: "wordpress",
    label: "WordPress",
    hint: "You write and change it in the browser. Most people take this.",
    icon: <PenLine size={28} strokeWidth={1.6} />,
  },
  {
    value: "shop",
    label: "A shop",
    hint: "WordPress with WooCommerce in it: goods, baskets, payments.",
    icon: <ShoppingBag size={28} strokeWidth={1.6} />,
  },
  {
    value: "files",
    label: "Files of my own",
    hint: "Pages that you made yourself, or PHP. A folder or a ZIP file.",
    icon: <FolderOpen size={28} strokeWidth={1.6} />,
  },
];
const elsewhere: Choice<Wish> = {
  value: "elsewhere",
  label: "I have a site elsewhere",
  hint: "It comes here with its mail, and stays up meanwhile.",
  icon: <ArrowLeftRight size={28} strokeWidth={1.6} />,
};

function Questions({
  project,
  sites,
  wish: asked,
  staff,
  room,
  onMade,
}: {
  project: Account;
  sites: Site[];
  wish?: string;
  staff: boolean;
  room?: { most: number; used: number };
  onMade: () => void;
}) {
  const projectId = project.id;
  const transport = useTransport();
  const queries = useQueryClient();
  const navigate = useNavigate();
  const me = useCurrentUser().data?.user;
  const catalogue = useQuery(
    CatalogService.method.listCatalogApps,
    { projectId },
    { staleTime: 60_000, refetchOnWindowFocus: false },
  );
  const zones = useQuery(ZoneService.method.listZones, { projectId }, { retry: false });
  const versions = usePhpVersions();
  const backends = useBackends(projectId);
  const apps = catalogue.data?.apps ?? [];
  const wordpress = apps.find((a) => a.wordpress);

  // What it shall be. The address of the page may say it, for whoever comes from the catalogue.
  const [chosen, setWish] = useState<Wish | undefined>(
    asked === "shop" || asked === "files" ? asked : undefined,
  );
  const wanted = apps.find((a) => (asked === "other" ? !a.wordpress : a.id === asked));
  const wish =
    chosen ??
    (wanted && !wanted.wordpress ? `app:${wanted.id}` : wordpress ? "wordpress" : "files");
  const app = apps.find((a) => a.id === appOf(wish));

  // Where people find it.
  const bases = basesOf(zones.data?.zones ?? [], sites);
  const [way, setPlace] = useState<Place>();
  const place = way ?? (bases.length > 0 ? "own" : "theirs");
  const [chosenBase, setBase] = useState("");
  const base = bases.includes(chosenBase) ? chosenBase : (bases[0] ?? "");
  const [label, setLabel] = useState("");
  const [domain, setDomain] = useState("");
  const address = addressFor(place, label, base, domain);
  const settled = useDebounced(address, 350);
  const looks = settled.includes(".") && place !== "later";
  const look = useQuery(
    SiteService.method.lookAtName,
    { projectId, domain: settled },
    { enabled: looks, retry: false, staleTime: 30_000, refetchOnWindowFocus: false },
  );
  const customerId = project.customerId;
  const goods = useQuery(
    AgainService.method.listGoods,
    { customerId },
    { enabled: !staff && !!customerId, retry: false, staleTime: 5 * 60_000 },
  );
  const says = saysOfAddress(
    place,
    label,
    base,
    looks && settled === address ? look.data : undefined,
  );
  useAsked("site", ({ fill = "" }) => {
    if (!fill) return;
    const at = bases.find((b) => fill === b || fill.endsWith(`.${b}`));
    if (at) {
      setPlace("own");
      setBase(at);
      setLabel(fill.slice(0, -at.length - 1));
    } else if (fill.includes(".")) {
      setPlace("theirs");
      setDomain(fill);
    } else setLabel(fill);
  });

  // What follows, unless somebody says something else.
  const [own, setOwn] = useState<Partial<Record<string, string>>>({});
  const [www, setWww] = useState<boolean>();
  const [queueWorker, setQueueWorker] = useState(true);
  const [scheduler, setScheduler] = useState(true);
  const [backend, setBackend] = useState("");
  const languages = wordpress?.wordpress?.languages ?? [];
  const value = {
    name: siteNameFor(
      address,
      wish,
      sites.map((s) => s.name),
    ),
    title: titleFor(place === "own" && !label ? base : address),
    language: suggestLanguage(languages, navigator.language),
    user: userFor(me),
    email: me?.email ?? "",
    php: defaultPhpVersion(versions),
    folder: "",
    ...own,
  };
  const set = (key: string) => (to: string) => setOwn((was) => ({ ...was, [key]: to }));
  const addWww = address !== "" && (www ?? wantsWww(address));
  const wide = useWide();
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>();

  if (catalogue.isPending || zones.isPending) return <p className="text-fg-muted">Loading…</p>;

  const isWordPress = wish === "wordpress" || wish === "shop";
  const answers = chosenBackend(backends, backend);
  const languageName = languages.find((l) => l.code === value.language)?.name;
  const words = isWordPress
    ? wish === "shop"
      ? "WordPress and WooCommerce"
      : "WordPress"
    : app?.name;
  const worked = isWordPress
    ? `It is called “${value.title}”${languageName ? `, in ${languageName}` : ""}. You sign in as ${value.user}, without a password.`
    : wish === "files"
      ? `${value.php ? `PHP ${value.php}, for plain pages too` : "Plain pages, without PHP"}. Its files are in ${value.folder || `sites/${value.name}`}.`
      : `Here it is called ${value.name}.`;

  async function make(besideOthers: boolean) {
    setError(undefined);
    const wrong =
      place !== "later" && !address
        ? "Enter where people shall find it, or decide that later."
        : says?.stop
          ? says.text
          : checkSiteName(value.name);
    if (wrong) {
      setError(new Error(wrong));
      if (wrong === checkSiteName(value.name)) setOpen(true);
      return;
    }
    setBusy(true);
    const all = { projectId, name: value.name, domain: address, addWww };
    try {
      let site: Site | undefined;
      if (isWordPress || app) {
        const made = await createClient(CatalogService, transport).installCatalogApp({
          ...all,
          catalogAppId: isWordPress ? wordpress?.id : app?.id,
          wordpress: isWordPress
            ? {
                title: value.title.trim(),
                language: value.language,
                adminUser: value.user.trim(),
                adminEmail: value.email.trim(),
                shop: wish === "shop",
              }
            : undefined,
          laravel: app?.laravel && { queueWorker, scheduler },
        });
        site = made.site;
      } else {
        const runs = wish === "own";
        const made = await createClient(SiteService, transport).createSite({
          ...all,
          kind: runs ? SiteKind.APP : value.php ? SiteKind.PHP : SiteKind.STATIC,
          phpVersion: runs ? "" : value.php,
          appProcessId: runs ? answers?.ref.processId : undefined,
          appContainer: runs ? answers?.ref.container : undefined,
          folder: runs ? "" : value.folder.trim(),
          besideOthers,
        });
        site = made.site;
      }
      await queries.invalidateQueries();
      if (site) {
        await navigate({
          to: projectPath,
          params: siteParams({ projectId, name: site.name }),
          state: { justMade: site.name },
        });
      }
      onMade();
    } catch (e) {
      setError(e);
      setBusy(false);
    }
  }

  /** What went wrong, and the button: beside the questions, or at the bottom of a phone. */
  const end = (
    <>
      {error !== undefined &&
        (domainProof(error) || (!isWordPress && !app) ? (
          <DomainRefused error={error} busy={busy} onAllow={() => void make(true)} />
        ) : (
          <Notice tone="danger">{errorMessage(error)}</Notice>
        ))}
      {wish === "elsewhere" ? (
        <SectionLink
          projectId={projectId}
          section="bring"
          className={`${buttonClasses({ variant: "primary", size: "md" })} w-full text-base`}
        >
          Bring it here
        </SectionLink>
      ) : (
        <Button type="submit" variant="primary" size="md" busy={busy} className="w-full text-base">
          {wish === "files" ? "Make its place" : "Put it online"}
        </Button>
      )}
    </>
  );
  const choices = staff ? kinds : [...kinds, elsewhere];
  const more: Choice<Wish>[] = [
    ...otherApps(apps).map((a) => ({ value: `app:${a.id}` as Wish, label: a.name })),
    ...(backends.length > 0 ? [{ value: "own" as Wish, label: "An app that runs here" }] : []),
  ];
  return (
    <form
      noValidate
      aria-label="New site"
      onSubmit={(e: FormEvent) => {
        e.preventDefault();
        if (wish !== "elsewhere") void make(false);
      }}
      className="flex flex-wrap items-start gap-6"
    >
      <div className="flex min-w-0 flex-[2_1_32rem] flex-col gap-7">
        <div className="flex flex-col gap-3.5">
          <ChoiceGroup
            legend="What shall it be?"
            large
            name="wish"
            layout="tiles"
            choices={
              wordpress
                ? choices
                : choices.filter((c) => c.value === "files" || c.value === "elsewhere")
            }
            value={wish}
            onChange={setWish}
          />
          {more.length > 0 && (
            <div className="flex flex-col gap-2.5 rounded-lg border border-line bg-surface px-5 py-4">
              <ChoiceGroup
                legend="Something else"
                name="other"
                layout="chips"
                choices={more}
                value={wish}
                onChange={setWish}
              />
              {app && (
                <AboutApp
                  app={app}
                  warnings={shortages(
                    app,
                    project.limits?.memoryBytes ?? 0n,
                    catalogue.data?.freeDiskBytes ?? 0n,
                    diskLeft(project),
                  )}
                />
              )}
              {wish === "own" && (
                <AppSelect
                  label="Which one answers"
                  apps={backends}
                  value={answers?.key ?? ""}
                  onChange={setBackend}
                />
              )}
            </div>
          )}
        </div>
        {wish === "elsewhere" ? (
          <section className="flex flex-col gap-1.5 rounded-xl border border-line bg-surface p-5">
            <h2 className="text-lg font-semibold">It keeps its address</h2>
            <p className="text-fg-muted">
              Over there, all goes on as before. You look at the copy here first. Then we tell you
              what to change, and visitors come here.
            </p>
          </section>
        ) : (
          <>
            <WhereQuestion
              place={place}
              bases={bases}
              base={base}
              label={label}
              domain={domain}
              says={says}
              sold={goods.data?.domains ? customerId : undefined}
              looking={looks && (settled !== address || look.isFetching)}
              onPlace={setPlace}
              onBase={setBase}
              onLabel={setLabel}
              onDomain={setDomain}
            />
            <More open={open} onOpen={setOpen} says={worked}>
              {isWordPress && (
                <>
                  <Field
                    label="Title"
                    value={value.title}
                    onChange={(e) => set("title")(e.target.value)}
                    autoComplete="off"
                  />
                  <SelectField
                    label="Language"
                    value={value.language}
                    onChange={(e) => set("language")(e.target.value)}
                  >
                    {languages.map((l) => (
                      <option key={l.code} value={l.code}>
                        {l.name}
                      </option>
                    ))}
                  </SelectField>
                  <Field
                    label="Your name in it"
                    hint="With which you sign in there. Not admin, which attackers try first."
                    value={value.user}
                    onChange={(e) => set("user")(e.target.value)}
                    autoComplete="off"
                    autoCapitalize="none"
                    spellCheck={false}
                  />
                  <Field
                    label="It writes to"
                    type="email"
                    hint="About updates, and what does not work."
                    value={value.email}
                    onChange={(e) => set("email")(e.target.value)}
                    autoComplete="off"
                  />
                </>
              )}
              {wish === "files" && (
                <>
                  <PhpVersionSelect
                    versions={versions}
                    value={value.php}
                    onChange={set("php")}
                    none="Plain pages, without PHP"
                  />
                  <Field
                    label="Folder"
                    hint="Where its files are in the project's home. Leave it empty for the usual one."
                    value={value.folder}
                    onChange={(e) => set("folder")(e.target.value)}
                    placeholder={usualFolder(value.name)}
                    autoComplete="off"
                    autoCapitalize="none"
                    spellCheck={false}
                    maxLength={200}
                  />
                </>
              )}
              <Field
                label="Site name"
                hint="Of the site here in the panel, and of its folder: small letters, digits and hyphens."
                value={value.name}
                onChange={(e) => set("name")(e.target.value)}
                autoComplete="off"
                autoCapitalize="none"
                spellCheck={false}
                maxLength={32}
              />
              {app?.laravel && (
                <div className="flex flex-col gap-3">
                  <Checkbox
                    label="A queue worker"
                    hint={`For jobs that the app puts aside, such as sending mail: ${app.laravel.queueWorkerCommand}`}
                    checked={queueWorker}
                    onChange={(e) => setQueueWorker(e.target.checked)}
                  />
                  <Checkbox
                    label="The scheduler, every minute"
                    hint={`For tasks at set times: ${app.laravel.schedulerCommand}`}
                    checked={scheduler}
                    onChange={(e) => setScheduler(e.target.checked)}
                  />
                </div>
              )}
              {address && !address.startsWith("www.") && (
                <div className="self-center">
                  <Checkbox
                    label={`Also www.${address}`}
                    hint="Whoever enters that gets to the site, too."
                    checked={addWww}
                    onChange={(e) => setWww(e.target.checked)}
                  />
                </div>
              )}
            </More>
          </>
        )}
      </div>
      <section
        aria-label="What you get"
        className="flex min-w-0 flex-[1_1_17rem] flex-col items-center gap-4.5 rounded-xl border border-line bg-surface p-6 lg:sticky lg:top-6"
      >
        <LitDoor light={0} className="hidden h-36 sm:block" />
        <div className="max-w-full text-center">
          <h2 className="text-lg font-semibold [overflow-wrap:anywhere]">
            {wish === "elsewhere"
              ? "A copy first"
              : isWordPress
                ? value.title
                : wish === "files"
                  ? `A place for ${titleFor(address)}`
                  : titleFor(address)}
          </h2>
          <p className="mt-0.5 text-sm text-fg-muted [overflow-wrap:anywhere]">
            {wish === "elsewhere"
              ? "At its address of now"
              : address || (place === "later" ? "At an address from us, for now" : " ")}
          </p>
        </div>
        <ul className="w-full divide-y divide-line border-t border-line text-sm max-sm:hidden">
          {getsOf(wish, words, languageName).map((g) => (
            <li key={g} className="py-2.5">
              {g}
            </li>
          ))}
        </ul>
        {wide && <div className="flex w-full flex-col gap-4">{end}</div>}
        {room && (
          <p className="text-center text-xs text-fg-muted">
            Part of {staff ? "the" : "your"} plan. {staff ? "It uses" : "You use"} {room.used} of{" "}
            {room.most} sites.
          </p>
        )}
      </section>
      {!wide && (
        // Above the bar at the bottom, where the thumb is.
        <div className="sticky bottom-14 z-10 -mx-4 -my-3 flex flex-[1_1_100%] flex-col gap-3 border-t border-line bg-surface px-4 py-3">
          {end}
        </div>
      )}
    </form>
  );
}

/** What comes with it, without anybody asking for it. */
function getsOf(wish: Wish, words: string | undefined, language?: string): string[] {
  const always = ["Its address, with a certificate"];
  if (wish === "elsewhere") {
    return [
      "With its mail and its databases",
      "You look at it before anybody else",
      "We compare it with the old one",
      "Nothing changes over there",
    ];
  }
  if (wish === "files") {
    return ["Plain pages and PHP", ...always, "Fast pages, if you like", "A copy each night"];
  }
  if (wish === "own") return ["The app that runs here already", ...always, "A copy each night"];
  if (appOf(wish)) {
    return [
      `${words}, and all that it needs`,
      ...always,
      ...(appOf(wish) === "laravel" ? [] : ["Closed until you have made your account"]),
      "A copy each night",
    ];
  }
  return [
    `${words}${language ? `, in ${language}` : ""}`,
    ...always,
    "Fast pages, if you like",
    "A copy each night",
  ];
}

function AboutApp({ app, warnings }: { app: CatalogApp; warnings: string[] }) {
  return (
    <div className="flex flex-col gap-2.5 text-sm">
      <p className="text-fg-muted">
        {app.summary} {describeNeeds(app)}.{" "}
        <a
          href={app.website}
          target="_blank"
          rel="noreferrer"
          className="underline underline-offset-4"
        >
          {app.name}'s website
        </a>
      </p>
      {warnings.map((w) => (
        <Notice key={w} tone="warning">
          {w}
        </Notice>
      ))}
    </div>
  );
}

/** What the page has worked out, and all of it to be changed. */
function More({
  open,
  onOpen,
  says,
  children,
}: {
  open: boolean;
  onOpen: (open: boolean) => void;
  says: string;
  children: ReactNode;
}) {
  const id = useId();
  return (
    <section className="rounded-xl border border-line bg-surface">
      <h2>
        <button
          type="button"
          aria-expanded={open}
          aria-controls={id}
          onClick={() => onOpen(!open)}
          className="flex w-full items-center gap-4 rounded-xl px-5 py-3.5 text-start hover:bg-canvas focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-focus"
        >
          <span className="min-w-0 flex-1">
            <span className="font-semibold">More</span>{" "}
            <span className="block text-sm font-normal text-fg-muted [overflow-wrap:anywhere]">
              {says}
            </span>
          </span>
          <ChevronDown
            aria-hidden
            size={20}
            className={`shrink-0 transition-transform motion-reduce:transition-none ${open ? "rotate-180" : ""}`}
          />
        </button>
      </h2>
      <div id={id} hidden={!open} className="px-5 pt-1 pb-5">
        <div className="grid items-start gap-4 sm:grid-cols-2">{children}</div>
      </div>
    </section>
  );
}

const icons: Record<Says["tone"], ReactNode> = {
  ok: <CircleCheck aria-hidden size={18} className="mt-0.5 shrink-0" />,
  wrong: <CircleAlert aria-hidden size={18} className="mt-0.5 shrink-0" />,
  so: <Info aria-hidden size={18} className="mt-0.5 shrink-0" />,
};
const colours: Record<Says["tone"], string> = {
  ok: "text-success-fg",
  wrong: "text-danger-fg",
  so: "text-fg-muted",
};

/** Where people find it: a name before a domain that is here, a domain that somebody has elsewhere, or later. */
function WhereQuestion({
  place,
  bases,
  base,
  label,
  domain,
  says,
  sold,
  looking,
  onPlace,
  onBase,
  onLabel,
  onDomain,
}: {
  place: Place;
  bases: string[];
  base: string;
  label: string;
  domain: string;
  says?: Says;
  /** The customer who can order a domain here. */
  sold?: string;
  looking: boolean;
  onPlace: (place: Place) => void;
  onBase: (base: string) => void;
  onLabel: (label: string) => void;
  onDomain: (domain: string) => void;
}) {
  const said = useId();
  const ways: [Place, string][] = (
    [
      ["own", bases.length > 1 ? "Put it below a domain of mine" : `Put it below ${bases[0]}`],
      ["theirs", "Use a domain that I have elsewhere"],
      ["later", "Decide later"],
    ] as [Place, string][]
  ).filter(([p]) => p !== place && (p !== "own" || bases.length > 0));
  return (
    <fieldset>
      <legend className="mb-3 text-lg font-semibold">Where shall people find it?</legend>
      <div className="flex flex-col gap-3.5 rounded-xl border border-line bg-surface p-5">
        {place === "own" && (
          <div className="flex items-end gap-2.5">
            <div className="min-w-24 flex-[1_1_6rem] sm:max-w-56">
              <Field
                label={bases.length > 1 ? "Its name" : "Its name, before your domain"}
                value={label}
                onChange={(e) => onLabel(e.target.value.toLowerCase().replace(/[\s._]+/g, "-"))}
                aria-describedby={said}
                autoComplete="off"
                autoCapitalize="none"
                spellCheck={false}
                maxLength={63}
              />
            </div>
            {bases.length > 1 ? (
              <div className="min-w-0 flex-1">
                <SelectField
                  label="Below your domain"
                  value={base}
                  onChange={(e) => onBase(e.target.value)}
                >
                  {bases.map((b) => (
                    <option key={b} value={b}>
                      .{b}
                    </option>
                  ))}
                </SelectField>
              </div>
            ) : (
              <span className="pb-2 font-medium max-sm:max-w-3/5 [overflow-wrap:anywhere]">
                .{base}
              </span>
            )}
          </div>
        )}
        {place === "theirs" && (
          <div className="max-w-sm">
            <Field
              label="Your domain"
              value={domain}
              onChange={(e) => onDomain(e.target.value)}
              placeholder="example.com"
              aria-describedby={said}
              autoComplete="off"
              autoCapitalize="none"
              spellCheck={false}
            />
          </div>
        )}
        <p id={said} role="status" className="min-h-6 text-sm">
          {says && !looking ? (
            <span className={`flex items-start gap-2 ${colours[says.tone]}`}>
              {icons[says.tone]}
              <span className="min-w-0 [overflow-wrap:anywhere]">{says.text}</span>
            </span>
          ) : (
            looking && <span className="text-fg-muted">We look…</span>
          )}
        </p>
        <div className="-mx-2 -mb-2 flex flex-wrap gap-x-3 border-t border-line pt-2">
          {ways.map(([p, text]) => (
            <Button key={p} variant="ghost" className="text-primary-fg" onClick={() => onPlace(p)}>
              {text}
            </Button>
          ))}
          {sold && (
            <Link
              to="/panel/order"
              search={{ customer: sold, what: "domain" }}
              className={`${buttonClasses({ variant: "ghost" })} text-primary-fg`}
            >
              Take a new domain
            </Link>
          )}
        </div>
      </div>
    </fieldset>
  );
}
