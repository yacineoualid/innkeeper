// SPDX-License-Identifier: AGPL-3.0-only

import { mailPorts } from "../../../lib/mail.ts";

/** What to enter where a mail program does not find it by itself. */
export function ProgramSettings({
  domain,
  server,
  webmail,
}: {
  domain: string;
  server: string;
  webmail: boolean;
}) {
  const page = `https://autoconfig.${domain}/`;
  const rows: [string, string][] = [
    ["User name", "the whole address"],
    ["Incoming mail (IMAP)", `${server}, port ${mailPorts.imap}, SSL/TLS`],
    ["Outgoing mail (SMTP)", `${server}, port ${mailPorts.sending}, SSL/TLS, with a password`],
    ["Or POP3", `${server}, port ${mailPorts.pop3}, SSL/TLS`],
  ];
  return (
    <div className="flex flex-col gap-3">
      {webmail && (
        <p>
          In the browser, everybody with a mailbox reads their mail, sorts it by rules, and has
          answers sent while they are away, at{" "}
          <a
            href={`https://webmail.${domain}/`}
            target="_blank"
            rel="noopener noreferrer"
            className="wrap-anywhere underline underline-offset-4"
          >
            https://webmail.{domain}/
          </a>
          . They sign in with their address and password.
        </p>
      )}
      <p>
        Thunderbird and many others need the address and a password only. For iPhones, iPads and
        Macs there is a file with the settings, at a page that you can give to everybody with a
        mailbox:{" "}
        <a
          href={page}
          target="_blank"
          rel="noopener noreferrer"
          className="wrap-anywhere underline underline-offset-4"
        >
          {page}
        </a>
      </p>
      <p>In Outlook, and wherever else you are asked for more:</p>
      <dl className="grid gap-x-4 gap-y-1 text-sm sm:grid-cols-[max-content_1fr]">
        {rows.map(([k, v]) => (
          <div key={k} className="contents">
            <dt className="text-fg-muted">{k}</dt>
            <dd className="break-words">{v}</dd>
          </div>
        ))}
      </dl>
    </div>
  );
}
