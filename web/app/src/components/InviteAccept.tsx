// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { type GetInvitationResponse, InvitationKind, InvitationService } from "@innkeeper/api";
import { Field, Notice, PrimaryButton } from "@innkeeper/ui";
import { type FormEvent, useState } from "react";
import { type AccountWords, accountLanguage, accountWords } from "../lib/accountWords.ts";
import { errorMessage } from "../lib/errors.ts";
import { useCurrentUser } from "../lib/session.ts";
import { createPasskey, passkeysSupported } from "../lib/webauthn.ts";
import { ConfirmAddress } from "./ConfirmAddress.tsx";
import { SignInForm } from "./SignInForm.tsx";

/**
 * Accepts the invitation that token belongs to, with a new account or the
 * one that already has the invited address, then calls onJoined.
 */
export function InviteAccept({ token, onJoined }: { token: string; onJoined: () => void }) {
  const invitation = useQuery(
    InvitationService.method.getInvitation,
    { token },
    { enabled: token !== "" },
  );

  if (!token) {
    return <p>This page needs the link from your invitation. Open the link you were sent.</p>;
  }
  if (invitation.isPending) return <p className="text-fg-muted">Checking the invitation…</p>;
  if (invitation.error) {
    return (
      <Notice tone="danger">
        {errorMessage(invitation.error)} Ask whoever invited you for a new one. If you ordered
        something, write to your host.
      </Notice>
    );
  }
  const inv = invitation.data;
  const language = accountLanguage(inv.order?.language);
  if (inv.confirms) return <ConfirmAddress token={token} email={inv.email} language={language} />;
  return (
    <div className="flex flex-col gap-5">
      {inv.order ? (
        <p>{accountWords[language].forOrder(inv.email, inv.order.number)}</p>
      ) : (
        <p>
          {inv.inviterName || "Someone"} invited <strong>{inv.email}</strong> to{" "}
          <InvitedTo invitation={inv} /> as <strong>{inv.roleName}</strong>.
        </p>
      )}
      <WithAccount token={token} invitation={inv} onJoined={onJoined} />
    </div>
  );
}

interface Invited {
  token: string;
  invitation: GetInvitationResponse;
  onJoined: () => void;
}

/**
 * Asks who is signed in, and goes on with the account that they have or a new one. What is below
 * must not ask again: as long as nobody is signed in, that would begin all of this anew.
 */
function WithAccount({ token, invitation: inv, onJoined }: Invited) {
  const me = useCurrentUser();
  if (me.isPending) return <p className="text-fg-muted">Checking your session…</p>;
  const signedInAs = me.data?.user?.email;
  // Whoever is signed in with the address goes on with that account, even if nobody has shown yet
  // that the address is theirs.
  const matches = signedInAs?.toLowerCase() === inv.email.toLowerCase();
  if (inv.accountExists || matches) {
    return (
      <ExistingAccount
        token={token}
        invitation={inv}
        signedInAs={signedInAs}
        matches={matches}
        onJoined={onJoined}
      />
    );
  }
  return (
    <NewAccount
      token={token}
      ordered={inv.order && accountWords[accountLanguage(inv.order.language)]}
      called={inv.order?.name}
      onJoined={onJoined}
    />
  );
}

function InvitedTo({ invitation: inv }: { invitation: GetInvitationResponse }) {
  switch (inv.kind) {
    case InvitationKind.CUSTOMER:
      return (
        <>
          the projects of <strong>{inv.organizationName}</strong>
        </>
      );
    case InvitationKind.PROJECT:
      return (
        <>
          the project <strong>{inv.projectName}</strong>
          {inv.organizationName && ` of ${inv.organizationName}`}
        </>
      );
    default:
      return "join the staff";
  }
}

function NewAccount({
  token,
  ordered: w,
  called = "",
  onJoined,
}: {
  token: string;
  /** The words for whoever ordered in the shop. */
  ordered?: AccountWords;
  /** The name that they entered there. */
  called?: string;
  onJoined: () => void;
}) {
  const transport = useTransport();
  const [name, setName] = useState(called);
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
    <form onSubmit={join} className="flex flex-col gap-4">
      {!supported && (
        <Notice tone="warning">
          {w?.unsupported ??
            "This browser cannot create passkeys here. Use a current browser, and open the link at the panel's own address over HTTPS."}
        </Notice>
      )}
      <Field
        label={w?.name ?? "Your name"}
        autoComplete="name"
        required
        maxLength={100}
        value={name}
        onChange={(e) => setName(e.target.value)}
      />
      {error && <Notice tone="danger">{error}</Notice>}
      <PrimaryButton busy={busy} disabled={!supported}>
        {w?.create ?? "Create passkey and join"}
      </PrimaryButton>
      <p className={w ? "text-sm text-fg-muted" : "text-xs text-fg-muted"}>
        {w?.passkey ??
          "Your browser or phone will ask you to create a passkey. You will use it to sign in; there is no password."}
      </p>
    </form>
  );
}

function ExistingAccount({
  token,
  invitation,
  signedInAs,
  matches,
  onJoined,
}: Invited & { signedInAs?: string; matches: boolean }) {
  const transport = useTransport();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const w = invitation.order && accountWords[accountLanguage(invitation.order.language)];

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

  if (matches) {
    return (
      <div className="flex flex-col gap-4">
        {error && <Notice tone="danger">{error}</Notice>}
        <PrimaryButton type="button" busy={busy} onClick={() => void accept()}>
          {w?.accept ?? "Accept the invitation"}
        </PrimaryButton>
      </div>
    );
  }
  return (
    <div className="flex flex-col gap-4">
      <p className="text-sm">
        {signedInAs
          ? (w?.otherAccount(signedInAs, invitation.email) ??
            `You are signed in as ${signedInAs}. Sign in with the passkey of ${invitation.email} to accept.`)
          : (w?.exists(invitation.email) ??
            `You already have an account. Sign in with its passkey to accept.`)}
      </p>
      {error && <Notice tone="danger">{error}</Notice>}
      <SignInForm label={w?.signIn} lost={w?.lost} onSignedIn={() => void accept()} />
    </div>
  );
}
