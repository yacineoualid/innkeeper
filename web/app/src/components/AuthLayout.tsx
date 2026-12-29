// SPDX-License-Identifier: AGPL-3.0-only

import type { ReactNode } from "react";
import { CancelLink } from "./CancelLink.tsx";
import { ControlPlaneStatus } from "./ControlPlaneStatus.tsx";
import { Logo } from "./Logo.tsx";
import { ReportLink } from "./ReportLink.tsx";
import { RunsOn } from "./RunsOn.tsx";
import { ThemeToggle } from "./ThemeToggle.tsx";
import { WithdrawLink } from "./WithdrawLink.tsx";

/** Frame for the setup and sign-in pages: one centred card. */
export function AuthLayout({
  title,
  intro,
  children,
  plain = false,
}: {
  title: string;
  intro?: ReactNode;
  children: ReactNode;
  /** For strangers: without what the footer says of the server. */
  plain?: boolean;
}) {
  return (
    <div className="flex min-h-dvh flex-col px-4 py-6">
      <header className="mx-auto flex w-full max-w-md items-center justify-between">
        <Logo />
        <ThemeToggle />
      </header>
      <main className="mx-auto flex w-full max-w-md flex-1 flex-col justify-center py-10">
        <div className="rounded-xl border border-line bg-surface p-6 shadow-xs sm:p-8">
          <h1 className="text-2xl font-semibold tracking-tight">{title}</h1>
          {intro && <div className="mt-2 text-fg-muted">{intro}</div>}
          <div className="mt-6">{children}</div>
        </div>
      </main>
      {!plain && (
        <footer className="mx-auto flex w-full max-w-md flex-wrap items-center justify-between gap-x-6 gap-y-2">
          <ControlPlaneStatus />
          <span className="flex flex-wrap items-center gap-x-6 gap-y-2">
            <CancelLink />
            <WithdrawLink />
            <ReportLink />
            <RunsOn />
          </span>
        </footer>
      )}
    </div>
  );
}
