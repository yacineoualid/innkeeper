// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { type GetInvitationResponse, InvitationKind, InvitationService } from "@innkeeper/api";
import { Field, Notice, PrimaryButton } from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { type FormEvent, useState } from "react";
import { errorMessage } from "../lib/errors.ts";
import { useCurrentUser } from "../lib/session.ts";
import { createPasskey, passkeysSupported } from "../lib/webauthn.ts";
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
        {errorMessage(invitation.error)} Ask the person who invited you for a new invitation.
      </Notice>
    );
  }
  const inv = invitation.data;
  return (
    <div className="flex flex-col gap-5">
      <p>
        {inv.inviterName || "Someone"} invited <strong>{inv.email}</strong> to{" "}
        <InvitedTo invitation={inv} /> as <strong>{inv.roleName}</strong>.
      </p>
      {inv.accountExists ? (
        <ExistingAccount token={token} invitation={inv} onJoined={onJoined} />
      ) : (
        <NewAccount token={token} onJoined={onJoined} />
      )}
    </div>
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

function NewAccount({ token, onJoined }: { token: string; onJoined: () => void }) {
  const transport = useTransport();
  const [name, setName] = useState("");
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
          This browser cannot create passkeys here. Use a current browser, and open the link at the
          panel's own address over HTTPS.
        </Notice>
      )}
      <Field
        label="Your name"
        autoComplete="name"
        required
        maxLength={100}
        value={name}
        onChange={(e) => setName(e.target.value)}
      />
      {error && <Notice tone="danger">{error}</Notice>}
      <PrimaryButton busy={busy} disabled={!supported}>
        Create passkey and join
      </PrimaryButton>
      <p className="text-xs text-fg-muted">
        Your browser or phone will ask you to create a passkey. You will use it to sign in; there is
        no password.
      </p>
    </form>
  );
}

function ExistingAccount({
  token,
  invitation,
  onJoined,
}: {
  token: string;
  invitation: GetInvitationResponse;
  onJoined: () => void;
}) {
  const transport = useTransport();
  const queryClient = useQueryClient();
  const me = useCurrentUser();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const signedInAs = me.data?.user?.email;
  const matches = signedInAs?.toLowerCase() === invitation.email.toLowerCase();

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

  if (me.isPending) return <p className="text-fg-muted">Checking your session…</p>;
  if (matches) {
    return (
      <div className="flex flex-col gap-4">
        {error && <Notice tone="danger">{error}</Notice>}
        <PrimaryButton type="button" busy={busy} onClick={() => void accept()}>
          Accept the invitation
        </PrimaryButton>
      </div>
    );
  }
  return (
    <div className="flex flex-col gap-4">
      <p className="text-sm">
        {signedInAs
          ? `You are signed in as ${signedInAs}. Sign in with the passkey of ${invitation.email} to accept.`
          : `You already have an account. Sign in with its passkey to accept.`}
      </p>
      {error && <Notice tone="danger">{error}</Notice>}
      <SignInForm
        onSignedIn={() => {
          // The session changed: read the new user, then accept.
          void queryClient.invalidateQueries();
          void accept();
        }}
      />
    </div>
  );
}
