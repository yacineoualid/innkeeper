// SPDX-License-Identifier: AGPL-3.0-only

import { Card } from "@innkeeper/ui";

const places = [
  {
    where: "In the EU",
    texts: [
      {
        name: "Terms of service",
        why: "What you owe each other: what is included, what happens if somebody does not pay, and how it ends. The Digital Services Act wants them to say what may not be hosted, and what you do about it.",
      },
      {
        name: "Privacy notice",
        why: "Which data of your customers you keep, what for, and for how long (GDPR, article 13).",
      },
      {
        name: "Agreement on processing data",
        why: "Your customers' sites and mailboxes hold data of other people. Whoever processes such data for somebody else needs a contract in writing (GDPR, article 28).",
      },
      {
        name: "Withdrawal within 14 days",
        why: "For consumers who buy at a distance: that they can withdraw, how, and a form for it (Consumer Rights Directive).",
      },
      {
        name: "Who you are",
        why: "Name, address, email, register and VAT number, easy to find on your site (e-Commerce Directive, article 5).",
      },
      {
        name: "Leaving for another host",
        why: "How long that takes, and what a customer can take along. The Data Act wants it in the contract for cloud services. Hosting may be one: ask.",
      },
    ],
  },
  {
    where: "In the UK",
    texts: [
      { name: "Terms of service", why: "As in the EU, but for the Digital Services Act." },
      { name: "Privacy notice", why: "As in the EU (UK GDPR, article 13)." },
      { name: "Agreement on processing data", why: "As in the EU (UK GDPR, article 28)." },
      {
        name: "Cancelling within 14 days",
        why: "For consumers who buy at a distance (Consumer Contracts Regulations 2013).",
      },
      {
        name: "Who you are",
        why: "Name, address, email, register and VAT number, easy to find (Electronic Commerce Regulations 2002, regulation 6).",
      },
    ],
  },
  {
    where: "In the USA",
    texts: [
      { name: "Terms of service", why: "What you owe each other, and what may not be hosted." },
      {
        name: "Privacy policy",
        why: "California wants one from every commercial site that collects data of people there, wherever you are.",
      },
      {
        name: "Copyright policy",
        why: "Whom to write to about stolen works, and that you end the accounts of those who do it again and again. Both, and an agent named at the Copyright Office, are among the conditions for not being liable for what customers upload (DMCA, 17 U.S.C. § 512).",
      },
      {
        name: "Renewal by itself",
        why: "What it costs, how often, and how to stop it, clear before they buy. California wants their consent to that apart from the rest, and other states have rules, too.",
      },
    ],
  },
];

/** Which texts a host usually needs, and for what (ADR-0045, decision 20). */
export function UsualTerms() {
  return (
    <Card
      title="Which texts hosts usually need"
      description="Innkeeper brings no legal texts but the EU's own model for withdrawing: they have to fit your business. This list is a beginning and no legal advice. Have somebody look at it who knows the law where you and your customers are."
    >
      <div className="flex flex-col gap-3">
        {places.map((p) => (
          <details key={p.where}>
            <summary className="cursor-pointer text-sm font-medium">{p.where}</summary>
            <dl className="mt-2 flex flex-col gap-2 text-sm">
              {p.texts.map((t) => (
                <div key={t.name}>
                  <dt className="font-medium">{t.name}</dt>
                  <dd className="text-fg-muted">{t.why}</dd>
                </div>
              ))}
            </dl>
          </details>
        ))}
      </div>
    </Card>
  );
}
