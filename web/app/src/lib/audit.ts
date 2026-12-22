// SPDX-License-Identifier: AGPL-3.0-only

/** Sentences for the actions the control plane writes to the audit log. */
const actions: Record<string, string> = {
  "setup.token_issued": "Setup link created",
  "setup.first_admin_created": "First administrator created",
  "auth.sign_in": "Signed in",
  "auth.sign_in_failed": "Sign-in refused",
  "auth.sign_out": "Signed out",
  "auth.passkey_clone_warning": "Possibly copied passkey refused",
  "auth.verified": "Confirmed with a passkey",
  "account.passkey_added": "Passkey added",
  "account.passkey_removed": "Passkey removed",
  "account.session_revoked": "Session signed out",
  "account.other_sessions_revoked": "Other sessions signed out",
  "team.invitation_created": "Staff invitation sent",
  "team.invitation_revoked": "Staff invitation cancelled",
  "team.invitation_accepted": "Staff invitation accepted",
  "team.member_role_changed": "Staff role changed",
  "team.member_removed": "Staff member removed",
  "recovery.link_issued": "Recovery link created",
  "recovery.completed": "Account recovered",
  "jobs.job_retried": "Job retried",
  "jobs.job_cancelled": "Job cancelled",
  "nodes.join_token_created": "Server join token created",
  "nodes.join_token_cancelled": "Server join token cancelled",
  "nodes.node_enrolled": "Server joined",
  "nodes.node_removed": "Server removed",
  "hosting.account_created": "Hosting account created",
  "hosting.account_updated": "Hosting account limits changed",
  "hosting.account_removed": "Hosting account removed",
  "hosting.site_created": "Site created",
  "hosting.site_updated": "Site changed",
  "hosting.site_removed": "Site removed",
  "hosting.domain_added": "Domain added",
  "hosting.domain_removed": "Domain removed",
  "hosting.path_route_added": "Path route added",
  "hosting.path_route_removed": "Path route removed",
  "hosting.process_started": "Process started",
  "hosting.process_stopped": "Process stopped",
  "hosting.process_restarted": "Process restarted",
  "hosting.process_run": "Scheduled job run by hand",
  "setup.answers_saved": "Setup answers saved",
  "setup.secret_set": "Settings secret stored",
  "setup.secret_cleared": "Settings secret removed",
  "setup.finished": "Setup finished",
  "nodes.node_roles_changed": "Server roles changed",
};

/** A sentence for an audit action, or the action itself if it is unknown. */
export function describeAction(action: string): string {
  return actions[action] ?? action;
}
