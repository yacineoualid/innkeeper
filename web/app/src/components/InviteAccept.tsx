// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { type GetInvitationResponse, InvitationKind, InvitationService } from "@innkeeper/api";
import { Button, Field, Notice } from "@innkeeper/ui";
import { Check, KeyRound, X } from "lucide-react";
import { type FormEvent, type ReactNode, useState } from "react";
import { accountWords } from "../lib/accountWords.ts";
import { errorMessage } from "../lib/errors.ts";
import type { FrontLanguage } from "../lib/frontWords.ts";
import { useCurrentUser } from "../lib/session.ts";
import { maysOf, wayInWords } from "../lib/wayInWords.ts";
import { createPasskey, passkeysSupported } from "../lib/webauthn.ts";
import { useFoot } from "./AuthLayout.tsx";
import { ConfirmAddress } from "./ConfirmAddress.tsx";
import { Doorway, formCard, WhatIsAPasskey } from "./front/Doorway.tsx";
import { SignInForm } from "./SignInForm.tsx";

/**
 * Accepts the invitation that token belongs to, with a new account or the
 * one that already has the invited address, then calls onJoined. It says first who asks
 * somebody in, to what, and what they can do there (ADR-0086).
 */
export function InviteAccept({
  token,
  language = "en",
  onJoined,
}: {
  token: string;
  language?: FrontLanguage;
  onJoined: () => void;
}) {
  const w = wayInWords[language];
  const a = accountWords[language];
  const { host } = useFoot(language);
  const invitation = useQuery(
    InvitationService.method.getInvitation,
    { token },
    { enabled: token !== "" },
  );

  if (!token) return <Doorway title={w.asked} intro={w.noLink} />;
  if (invitation.isPending) return <Doorway title={w.moment} />;
  if (invitation.error) {
    return (
      <Doorway title={w.asked}>
        <Notice tone="danger">
          {errorMessage(invitation.error)} {w.badLink}
        </Notice>
      </Doorway>
    );
  }
  const inv = invitation.data;
  if (inv.confirms) {
    return (
      <Doorway title={a.confirmTitle}>
        <ConfirmAddress token={token} email={inv.email} language={language} />
      </Doorway>
    );
  }
  const order = inv.order;
  return (
    <Doorway
      title={order ? a.title(order.host) : inv.inviterName ? w.asks(inv.inviterName) : w.asked}
      intro={order ? a.intro : <InvitedTo invitation={inv} host={host} language={language} />}
    >
      {order ? (
        <p className="text-center">{a.forOrder(inv.email, order.number)}</p>
      ) : (
        <Mays invitation={inv} language={language} />
      )}
      <WithAccount token={token} invitation={inv} language={language} onJoined={onJoined} />
      <WhatIsAPasskey language={language} />
    </Doorway>
  );
}

/** To what it is, in a sentence. */
function InvitedTo({
  invitation: inv,
  host,
  language,
}: {
  invitation: GetInvitationResponse;
  host: string;
  language: FrontLanguage;
}) {
  const w = wayInWords[language];
  const [before, name, after] =
    inv.kind === InvitationKind.PROJECT
      ? w.toProject(inv.projectName, inv.organizationName, host)
      : inv.kind === InvitationKind.CUSTOMER
        ? w.toCustomer(inv.organizationName, host)
        : w.toStaff(inv.roleName, host);
  return (
    <p>
      {before}
      <strong className="font-semibold text-fg">{name}</strong>
      {after}
    </p>
  );
}

/** What they can do there, and what not: that is for knowing before they say yes. */
function Mays({
  invitation: inv,
  language,
}: {
  invitation: GetInvitationResponse;
  language: FrontLanguage;
}) {
  const w = wayInWords[language];
  const staff = inv.kind !== InvitationKind.PROJECT && inv.kind !== InvitationKind.CUSTOMER;
  const { can, cannot } = maysOf(inv.permissions, staff, inv.kind === InvitationKind.PROJECT);
  if (can.length === 0) return null;
  const line = (id: string, icon: ReactNode, before: string, text: string) => (
    <li key={id} className="flex min-h-12 items-center gap-3.5 py-2">
      {icon}
      <span>
        <span className="sr-only">{before}</span>
        {text}
      </span>
    </li>
  );
  const mark = { "aria-hidden": true, size: 17, strokeWidth: 2.4 } as const;
  return (
    <ul
      aria-label={w.may}
      className="divide-y divide-line rounded-2xl border border-line bg-surface px-5 py-1 sm:px-6"
    >
      {can.map((m) =>
        line(m, <Check {...mark} className="shrink-0 text-success-fg" />, w.yes, w.mays[m]),
      )}
      {cannot.map((m) =>
        line(m, <X {...mark} className="shrink-0 text-fg-muted" />, w.no, w.mays[m]),
      )}
    </ul>
  );
}

interface Invited {
  token: string;
  invitation: GetInvitationResponse;
  language: FrontLanguage;
  onJoined: () => void;
}

/**
 * Asks who is signed in, and goes on with the account that they have or a new one. What is below
 * must not ask again: as long as nobody is signed in, that would begin all of this anew.
 */
function WithAccount(p: Invited) {
  const me = useCurrentUser();
  const inv = p.invitation;
  if (me.isPending) {
    return <p className="text-center text-fg-muted">{wayInWords[p.language].moment}</p>;
  }
  const signedInAs = me.data?.user?.email;
  // Whoever is signed in with the address goes on with that account, even if nobody has shown yet
  // that the address is theirs.
  const matches = signedInAs?.toLowerCase() === inv.email.toLowerCase();
  if (inv.accountExists || matches) {
    return <ExistingAccount {...p} signedInAs={signedInAs} matches={matches} />;
  }
  return <NewAccount {...p} />;
}

function NewAccount({ token, invitation: inv, language, onJoined }: Invited) {
  const w = wayInWords[language];
  const a = accountWords[language];
  const transport = useTransport();
  // Whoever ordered has entered their name there.
  const [name, setName] = useState(inv.order?.name ?? "");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const supported = passkeysSupported();

  async function join(event: FormEvent) {
    event.preventDefault();
    setBusy(true);
    setError(undefined);
    try {
      const invitations = createClient(InvitationService, transport);
      const begin = await invitations.beginAcceptInvitation({ token, name });
      const credentialJson = await createPasskey(begin.creationOptionsJson);
      await invitations.finishAcceptInvitation({ ceremonyId: begin.ceremonyId, credentialJson });
      onJoined();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <form onSubmit={join} className="flex flex-col gap-5">
      {!supported && <Notice tone="warning">{inv.order ? a.unsupported : w.unsupported}</Notice>}
      <Field
        label={w.name}
        hint={inv.order ? undefined : w.nameHint(inv.inviterName, inv.email)}
        autoComplete="name"
        required
        maxLength={100}
        value={name}
        onChange={(e) => setName(e.target.value)}
      />
      {error && <Notice tone="danger">{error}</Notice>}
      <Button
        type="submit"
        variant="primary"
        size="lg"
        busy={busy}
        disabled={!supported}
        className="min-h-14 w-full gap-3"
      >
        {!busy && <KeyRound aria-hidden size={18} />}
        {w.comeIn}
      </Button>
    </form>
  );
}

function ExistingAccount({
  token,
  invitation: inv,
  language,
  signedInAs,
  matches,
  onJoined,
}: Invited & { signedInAs?: string; matches: boolean }) {
  const w = wayInWords[language];
  const a = accountWords[language];
  const transport = useTransport();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();

  async function accept() {
    setBusy(true);
    setError(undefined);
    try {
      await createClient(InvitationService, transport).acceptInvitation({ token });
      onJoined();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  const says = inv.order ? a : undefined;
  return (
    <div className="flex flex-col gap-5">
      {!matches && (
        <p className={formCard}>
          {signedInAs
            ? (says?.otherAccount ?? w.otherAccount)(signedInAs, inv.email)
            : (says?.exists(inv.email) ?? w.exists)}
        </p>
      )}
      {error && <Notice tone="danger">{error}</Notice>}
      {matches ? (
        <Button
          variant="primary"
          size="lg"
          busy={busy}
          onClick={() => void accept()}
          className="min-h-14 w-full"
        >
          {says?.accept ?? w.accept}
        </Button>
      ) : (
        <SignInForm language={language} onSignedIn={() => void accept()} />
      )}
    </div>
  );
}
