// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import {
  FakesAdvice,
  type GetMailReportsResponse,
  type ListMailRecordsResponse,
  type ListMailResponse,
  type MailDomain,
  MailRecordPurpose,
  MailRecordState,
  MailService,
  MailUse,
} from "@innkeeper/api";
import { Button, Card, type Check, Checks, Dialog, SelectField, textLink } from "@innkeeper/ui";
import { useState } from "react";
import { SectionLink } from "../ProjectNav.tsx";
import { ProgramSettings } from "./ProgramSettings.tsx";

/** How the mail of the only domain does, as far as one can see it from outside, and what could be better. */
export function DomainChecks({ domain: d }: { domain: MailDomain }) {
  // It asks the DNS nine questions, so not all the time.
  const quiet = { refetchOnWindowFocus: false, retry: false } as const;
  const records = useQuery(MailService.method.listMailRecords, { domainId: d.id }, quiet).data;
  const reports = useQuery(MailService.method.getMailReports, { domainId: d.id }, quiet).data;
  const to = (text: string) => (
    <SectionLink projectId={d.projectId} section="email" item={d.name} className={textLink}>
      {text}
    </SectionLink>
  );
  return (
    <Card title={d.name} actions={to("All about it")}>
      <Checks
        label={`How the mail of ${d.name} is`}
        checks={checksOf(d, records, reports).map(({ mends, ...c }) => ({
          ...c,
          action: mends && to(mends),
        }))}
      />
    </Card>
  );
}

type Found = Omit<Check, "action"> & {
  /** What the link to all about it is called, if that is where it is mended. */
  mends?: string;
};

/** What there is to say of a domain's mail, by what others find in the DNS and what they report. */
export function checksOf(
  d: Pick<MailDomain, "use" | "proof" | "foundServers" | "name">,
  records?: Pick<ListMailRecordsResponse, "records">,
  reports?: Pick<GetMailReportsResponse, "advice">,
): Found[] {
  if (d.proof) {
    return [
      {
        id: "proof",
        state: "bad",
        title: "It has no mail here yet",
        children: "Its mail came here for somebody else before. Show that the domain is yours.",
        mends: "How that goes",
      },
    ];
  }
  const all: Found[] = [];
  const now = d.foundServers.join(", ");
  if (d.use === MailUse.USED) all.push({ id: "use", state: "good", title: "Its mail comes here" });
  else if (d.use === MailUse.NO_LONGER) {
    all.push({
      id: "use",
      state: "bad",
      title: "Its mail does not come here any more",
      children: now ? `It goes to ${now}.` : "It goes nowhere.",
      mends: "What to do",
    });
  } else {
    all.push({
      id: "use",
      state: "better",
      title: now ? "Its mail still arrives elsewhere" : "Nobody finds where its mail goes yet",
      children: "Make all mailboxes first, and then let it come here.",
      mends: "Let it come here",
    });
  }
  const state = (p: MailRecordPurpose) => records?.records.find((r) => r.purpose === p)?.state;
  const spf = state(MailRecordPurpose.SPF);
  const dkim = state(MailRecordPurpose.DKIM);
  if (spf === MailRecordState.MISSING || spf === MailRecordState.OTHER) {
    all.push({
      id: "spf",
      state: "bad",
      title: "Others may take your mail for spam",
      children: "The DNS does not say that this server may send for you.",
      mends: "What is missing",
    });
  }
  if (dkim === MailRecordState.THERE) {
    all.push({
      id: "dkim",
      state: "good",
      title: "What you send is signed",
      children: "So others see that it is from you.",
    });
  } else if (dkim !== undefined && dkim !== MailRecordState.UNSPECIFIED) {
    all.push({
      id: "dkim",
      state: "bad",
      title: "What you send has no signature that others can check",
      children: "Many take it for spam then.",
      mends: "What is missing",
    });
  }
  switch (reports?.advice) {
    case FakesAdvice.DONE:
      all.push({ id: "fakes", state: "good", title: "Others refuse fakes in your name" });
      break;
    case FakesAdvice.READY:
      all.push({
        id: "fakes",
        state: "better",
        title: "Others could write in your name",
        children: "What you sent could prove that it is from you. Now others can refuse the rest.",
        mends: "Have them refuse fakes",
      });
      break;
    case FakesAdvice.OWN_FAIL:
      all.push({
        id: "fakes",
        state: "bad",
        title: "Some of your own mail could not prove that it is from you",
        mends: "See which",
      });
      break;
  }
  return all;
}

/** How one reads the mail elsewhere than here: in a program, on a phone, or in webmail. */
export function ReadElsewhere({ mail }: { mail: ListMailResponse }) {
  const [open, setOpen] = useState(false);
  const [name, setName] = useState(mail.domains[0]?.name ?? "");
  const only = mail.domains.length === 1 ? mail.domains[0] : undefined;
  const page = only && `webmail.${only.name}`;
  return (
    <Card title="Reading it elsewhere">
      <div className="flex flex-col gap-3">
        <p className="text-fg-muted">
          With the address and a password, in any mail program
          {mail.webmail && (
            <>
              , and in the browser at{" "}
              {page ? (
                <a
                  href={`https://${page}/`}
                  target="_blank"
                  rel="noopener noreferrer"
                  className="wrap-anywhere text-fg underline underline-offset-4"
                >
                  {page}
                </a>
              ) : (
                "webmail. and the domain"
              )}
            </>
          )}
          .
        </p>
        <div>
          <Button onClick={() => setOpen(true)}>Set up a phone or a computer</Button>
        </div>
      </div>
      <Dialog open={open} onOpenChange={setOpen} title="Set up a phone or a computer">
        <div className="flex flex-col gap-4">
          {!only && (
            <SelectField
              label="For an address under"
              value={name}
              onChange={(e) => setName(e.target.value)}
            >
              {mail.domains.map((d) => (
                <option key={d.id} value={d.name}>
                  {d.name}
                </option>
              ))}
            </SelectField>
          )}
          <ProgramSettings
            domain={only?.name ?? name}
            server={mail.server}
            webmail={mail.webmail}
          />
        </div>
      </Dialog>
    </Card>
  );
}
