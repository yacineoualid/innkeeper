// SPDX-License-Identifier: AGPL-3.0-only

import type { Setup } from "@innkeeper/api";
import { AiProvider } from "@innkeeper/api";
import { buttonClasses, LitDoor } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { ArrowLeftRight, Plus, UserRound } from "lucide-react";
import type { ReactNode } from "react";
import { capital, inWords } from "../../lib/format.ts";
import { hasPlace, purposeOf } from "../../lib/setup.ts";

/** The setup is done: what most people do next, and what was left for later. */
export function LightsOn({ setup }: { setup: Setup }) {
  const left = leftOpen(setup);
  const name = setup.localServer?.name;
  const use = setup.answers && purposeOf(setup.answers);
  return (
    <>
      <div className="flex flex-col items-center gap-5 text-center">
        <div className="relative">
          <span
            aria-hidden
            className="absolute -inset-x-16 -top-10 bottom-0 bg-[radial-gradient(closest-side,var(--color-lamp),transparent)] opacity-40"
          />
          <LitDoor light={1} label="The door of the inn, lit" className="relative h-52" />
        </div>
        <div>
          <h1
            id="question"
            tabIndex={-1}
            className="text-3xl font-semibold tracking-tight outline-none sm:text-4xl"
          >
            The lights are on
          </h1>
          <p className="mt-2.5 text-fg-muted sm:text-lg">
            {name ? `${name} is ready for its first website.` : "Innkeeper is set up."}
            {left.length > 0 &&
              ` ${capital(inWords(left.length))} ${left.length === 1 ? "thing" : "things"} can wait until later.`}
          </p>
        </div>
      </div>
      <ul aria-label="What to do next" className="grid gap-3.5 sm:grid-cols-3">
        <Next
          to={use === "own" ? "/panel" : "/console/accounts"}
          icon={<Plus size={24} />}
          title="Add a website"
        >
          WordPress, or what you have. It begins with a project
        </Next>
        <Next to="/console/moves" icon={<ArrowLeftRight size={24} />} title="Bring what you have">
          {use === "business" ? "From cPanel, with WHMCS or without" : "From a server with cPanel"}
        </Next>
        {use === "own" ? (
          <Next to="/console/staff" icon={<UserRound size={24} />} title="Invite somebody">
            Who helps you with this server
          </Next>
        ) : (
          <Next to="/console/customers" icon={<UserRound size={24} />} title="Invite somebody">
            {use === "business" ? "Your first customer" : "Your first client"}
          </Next>
        )}
      </ul>
      {left.length > 0 && (
        <section
          aria-label="Left for later"
          className="divide-y divide-line rounded-2xl border border-line bg-surface px-5"
        >
          {left.map((l) => (
            <div key={l.title} className="flex flex-wrap items-center gap-x-5 gap-y-2.5 py-3.5">
              <div className="min-w-0 flex-[1_1_16rem]">
                <h2 className="font-semibold">{l.title}</h2>
                <p className="text-sm text-fg-muted">{l.why}</p>
              </div>
              <Link to={l.to} hash={l.hash} className={buttonClasses()}>
                {l.button}
              </Link>
            </div>
          ))}
        </section>
      )}
      <p className="text-center text-sm">
        <Link to="/console" className="font-medium underline underline-offset-4">
          Go to the overview
        </Link>
      </p>
    </>
  );
}

function Next({
  to,
  icon,
  title,
  children,
}: {
  to: string;
  icon: ReactNode;
  title: string;
  children: ReactNode;
}) {
  return (
    <li className="relative flex flex-col gap-2 rounded-2xl border border-line bg-surface p-5 has-[a:hover]:border-line-strong">
      <span aria-hidden className="text-primary-fg">
        {icon}
      </span>
      <Link
        to={to}
        className="text-lg font-semibold after:absolute after:inset-0 after:rounded-2xl focus-visible:outline-none focus-visible:after:outline-2 focus-visible:after:outline-focus"
      >
        {title}
      </Link>
      <span className="text-sm text-fg-muted">{children}</span>
    </li>
  );
}

interface Left {
  title: string;
  why: string;
  button: string;
  to: string;
  hash?: string;
}

/** What nobody has answered yet, or has to take away, the most important first. */
export function leftOpen(setup: Setup): Left[] {
  const a = setup.answers;
  const out: Left[] = [];
  if (!setup.localServer) {
    out.push({
      title: "This server has not joined yet",
      why: "So nothing can run on it. The installer joins it, or you add it by hand.",
      button: "Look at the servers",
      to: "/console/servers",
    });
  }
  out.push(
    hasPlace(a)
      ? {
          title: "The key to your backups is only here",
          why: "Without the recovery kit, nobody can open them once this server is lost.",
          button: "Take the recovery kit",
          to: "/console/settings",
          hash: "backups",
        }
      : {
          title: "Nothing is backed up",
          why: "If a disk breaks, each site is gone for good.",
          button: "Choose a place",
          to: "/console/settings",
          hash: "backups",
        },
  );
  if (!a?.email?.host) {
    out.push({
      title: "Nobody hears of it if something breaks",
      why: "This server needs a way to send emails.",
      button: "Set up email",
      to: "/console/settings",
      hash: "email",
    });
  }
  if (a && purposeOf(a) === "business") {
    out.push(
      a.business?.legalName
        ? {
            title: "Your bills need a little more",
            why: "Such as your bank account, and how you write their numbers. Look through it before you sell.",
            button: "Look at who sells",
            to: "/console/sales/seller",
          }
        : {
            title: "Nobody knows who sells",
            why: "Your bills and your shop name you. You cannot sell before that.",
            button: "Say who sells",
            to: "/console/sales/seller",
          },
    );
  }
  if (!a?.ai?.provider || a.ai.provider === AiProvider.NONE) {
    out.push({
      title: "There is no language model",
      why: "It can say what is wrong here. You need not have one.",
      button: "Add a model",
      to: "/console/settings",
      hash: "ai",
    });
  }
  return out;
}
