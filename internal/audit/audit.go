// SPDX-License-Identifier: AGPL-3.0-only

// Package audit writes and verifies the audit log: an append-only,
// hash-chained record of security-relevant actions (ADR-0009).
//
// Each event stores the SHA-256 hash of the event before it, so removing or
// changing an event breaks the chain from that point on. The database also
// rejects updates and deletes with a trigger.
package audit

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"net/netip"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// Actions recorded in the audit log.
const (
	ActionSetupTokenIssued  = "setup.token_issued" //nolint:gosec // an action name, not a credential
	ActionFirstAdminCreated = "setup.first_admin_created"

	ActionSignIn       = "auth.sign_in"
	ActionSignInLink   = "auth.link_made"
	ActionSignInFailed = "auth.sign_in_failed"
	ActionSignOut      = "auth.sign_out"
	ActionCloneWarning = "auth.passkey_clone_warning"
	ActionVerified     = "auth.verified"

	ActionPasskeyAdded            = "account.passkey_added"
	ActionPasskeyRemoved          = "account.passkey_removed"
	ActionSessionRevoked          = "account.session_revoked"
	ActionOtherSessionsRevoked    = "account.other_sessions_revoked"
	ActionInvitationCreated       = "team.invitation_created"
	ActionInvitationRevoked       = "team.invitation_revoked"
	ActionInvitationAccepted      = "team.invitation_accepted"
	ActionProgramCreated          = "programs.created"
	ActionProgramChanged          = "programs.changed"
	ActionProgramKeyAdded         = "programs.key_added"
	ActionProgramKeyEnded         = "programs.key_ended"
	ActionProgramStopped          = "programs.stopped"
	ActionProgramGoesOn           = "programs.goes_on"
	ActionProgramRemoved          = "programs.removed"
	ActionProgramProjectGiven     = "programs.project_given"
	ActionProgramProjectFound     = "programs.project_found"
	ActionProgramProjectTaken     = "programs.project_taken"
	ActionPersonByProgram         = "people.added_by_program"
	ActionAddressByProgram        = "account.address_by_program"
	ActionProgramsForCustomers    = "programs.for_customers"
	ActionHookCreated             = "programs.hook_created"
	ActionHookChanged             = "programs.hook_changed"
	ActionHookSecret              = "programs.hook_secret_changed" //nolint:gosec // an action name, not a credential
	ActionHookStopped             = "programs.hook_stopped"
	ActionHookGoesOn              = "programs.hook_goes_on"
	ActionHookRemoved             = "programs.hook_removed"
	ActionCustomerKnown           = "customers.known"
	ActionCustomerNew             = "customers.new_again"
	ActionCustomerCreated         = "customers.created"
	ActionCustomerBrand           = "customers.brand_changed"
	ActionResellerMade            = "resellers.made"
	ActionResellerEnded           = "resellers.ended"
	ActionResellerGiven           = "resellers.customer_given"
	ActionResellerPlan            = "resellers.plan_changed"
	ActionResellerStopped         = "resellers.stopped"
	ActionResellerGoesOn          = "resellers.goes_on"
	ActionResellerProjectsStopped = "resellers.projects_suspended"
	ActionResellerProjectsGoOn    = "resellers.projects_go_on"
	ActionResellerPlanSaved       = "resellers.plan_saved"
	ActionResellerPlanRemoved     = "resellers.plan_removed"
	ActionBrandSender             = "brands.sender_changed"
	ActionBrandNameServers        = "brands.name_servers_changed"
	ActionBrandCreated            = "brands.created"
	ActionBrandChanged            = "brands.changed"
	ActionBrandRemoved            = "brands.removed"
	ActionCustomerRenamed         = "customers.renamed"
	ActionCustomerNoted           = "customers.noted"
	ActionCustomerRemoved         = "customers.removed"
	ActionCustomerPlaces          = "customers.places_changed"
	ActionZoneCreated             = "zones.created"
	ActionZoneChanged             = "zones.changed"
	ActionZoneRemoved             = "zones.removed"
	ActionMailDomainAdded         = "mail.domain_added"
	ActionMailDomainChanged       = "mail.domain_changed"
	ActionMailDomainRemoved       = "mail.domain_removed"
	ActionMailboxCreated          = "mail.mailbox_created"
	ActionMailboxChanged          = "mail.mailbox_changed"
	ActionMailboxRemoved          = "mail.mailbox_removed"
	ActionMailFetchStarted        = "mail.fetch_started"
	ActionMailFetchEnded          = "mail.fetch_ended"
	ActionSenderLetGo             = "mail.sender_let_go"
	ActionMailPasswordAdded       = "mail.password_added"
	ActionMailPasswordRemoved     = "mail.password_removed"
	ActionMailAddressSaved        = "mail.address_saved"
	ActionMailAddressRemoved      = "mail.address_removed"
	ActionZoneSigned              = "zones.signed"
	ActionZoneLeaving             = "zones.signing_leaves"
	ActionZoneUnsigned            = "zones.unsigned"
	ActionNameServerAddress       = "name_servers.address_changed"
	ActionNameServerCopyAdded     = "name_servers.copy_added"
	ActionNameServerCopyKey       = "name_servers.copy_key_shown"
	ActionNameServerCopyRemoved   = "name_servers.copy_removed"
	ActionNewSiteDomain           = "sites.new_domain_changed"
	ActionProjectMoved            = "customers.project_moved"
	ActionPlanCreated             = "plans.created"
	ActionPlanUpdated             = "plans.updated"
	ActionPlanRemoved             = "plans.removed"
	ActionSellerSaved             = "sales.seller_saved"
	ActionSellerAdded             = "sales.seller_added"
	// ActionSellerBegins is for a reseller who sells to their customers here from now on.
	ActionSellerBegins            = "sales.seller_begins"
	ActionSellerBrand             = "sales.seller_brand"
	ActionProductCreated          = "sales.product_created"
	ActionProductUpdated          = "sales.product_updated"
	ActionProductRemoved          = "sales.product_removed"
	ActionPricesChanged           = "sales.prices_changed"
	ActionSubscriptionStarted     = "sales.subscription_started"
	ActionOrderAccepted           = "shop.order_accepted"
	ActionOrderLapsed             = "shop.order_lapsed"
	ActionOrderWaits              = "shop.order_waits"
	ActionOrderLetIn              = "shop.order_let_in"
	ActionOrderRefused            = "shop.order_refused"
	ActionUnwelcomeAdded          = "shop.unwelcome_added"
	ActionUnwelcomeRemoved        = "shop.unwelcome_removed"
	ActionShopSet                 = "shop.set"
	ActionTermsRole               = "sales.terms_role_set"
	ActionVoucherCreated          = "sales.voucher_created"
	ActionVoucherStopped          = "sales.voucher_stopped"
	ActionPriceAgreed             = "sales.price_agreed"
	ActionSubscriptionEnded       = "sales.subscription_ended"
	ActionSubscriptionUnbrought   = "sales.subscription_unbrought"
	ActionTermsPublished          = "sales.terms_published"
	ActionTermsRetired            = "sales.terms_retired"
	ActionTermsAgreed             = "sales.terms_agreed"
	ActionTaxesSaved              = "sales.taxes_saved"
	ActionTaxRateAdded            = "sales.tax_rate_added"
	ActionTaxRateRemoved          = "sales.tax_rate_removed"
	ActionBuyerSaved              = "sales.buyer_saved"
	ActionTaxNumberChecked        = "sales.tax_number_checked"
	ActionTaxNumberAccepted       = "sales.tax_number_accepted"
	ActionBillingSettingsSaved    = "billing.settings_saved"
	ActionInvoiceIssued           = "billing.invoice_issued"
	ActionInvoiceCredited         = "billing.invoice_credited"
	ActionInvoiceWrittenOff       = "billing.invoice_written_off"
	ActionPaymentRecorded         = "billing.payment_recorded"
	ActionPaymentTakenBack        = "billing.payment_taken_back"
	ActionRefundRecorded          = "billing.refund_recorded"
	ActionAutomaticBilling        = "billing.automatic_set"
	ActionOldBillingUploaded      = "old_billing.uploaded"
	ActionOldBillingDecided       = "old_billing.decided"
	ActionOldBillingAsked         = "old_billing.asked"
	ActionOldBillingSaved         = "old_billing.saved"
	ActionOldBillingForgotten     = "old_billing.forgotten"
	ActionOldBillingStopped       = "old_billing.stopped"
	ActionOldClientsAsked         = "old_billing.clients_asked"
	ActionOldClientCame           = "old_billing.client_came"
	ActionOldClientWentBack       = "old_billing.client_went_back"
	ActionOldCardsAsked           = "old_billing.cards_asked"
	ActionOldClientsWritten       = "old_billing.clients_written"
	ActionBilledToSet             = "billing.billed_to_set"
	ActionEndingPlanned           = "billing.ending_planned"
	ActionEndingTakenBack         = "billing.ending_taken_back"
	ActionCancellationReceived    = "billing.cancellation_received"
	ActionCancellationClosed      = "billing.cancellation_closed"
	ActionWithdrawalReceived      = "billing.withdrawal_received"
	ActionWithdrawn               = "billing.withdrawn"
	ActionWithdrawalRefused       = "billing.withdrawal_refused"
	ActionWithdrawalClosed        = "billing.withdrawal_closed"
	ActionChangePlanned           = "billing.change_planned"
	ActionChanged                 = "billing.changed"
	ActionPriceChangeStarted      = "billing.price_change_started"
	ActionPriceChangeStopped      = "billing.price_change_stopped"
	ActionPriceChangeAnswered     = "billing.price_change_answered"
	ActionReminders               = "billing.reminders_set"
	ActionEndingRules             = "billing.ending_rules"
	ActionLimitPassed             = "billing.limit_passed"
	ActionBankFileLoaded          = "billing.bank_file_loaded"
	ActionBankEntriesSetAside     = "billing.bank_entries_set_aside"
	ActionGatewayConnected        = "billing.gateway_connected"
	ActionRegistrarConnected      = "domain.registrar_connected"
	ActionRegistrarSecretReplaced = "domain.registrar_secret_replaced"
	ActionRegistrarDisconnected   = "domain.registrar_disconnected"
	ActionEndingsAdded            = "domain.endings_added"
	ActionEndingPriced            = "domain.ending_priced"
	ActionEndingsOnSale           = "domain.endings_on_sale"
	ActionEndingsOffSale          = "domain.endings_off_sale"
	ActionEndingRegistrarSet      = "domain.ending_registrar_set"
	ActionEndingRemoved           = "domain.ending_removed"
	// A domain for a customer: it is theirs, or it could not be had, or the staff had it tried again.
	ActionDomainRegistered = "domain.registered"
	ActionDomainLost       = "domain.lost"
	ActionDomainRetried    = "domain.tried_again"
	ActionDomainToLead     = "domain.to_lead"
	ActionDomainLeads      = "domain.leads"
	ActionDomainStays      = "domain.stays"
	ActionDomainHolder     = "domain.holder_changed"
	ActionDomainLocked     = "domain.locked"
	ActionDomainUnlocked   = "domain.unlocked"
	ActionDomainCode       = "domain.code_read"
	ActionDomainLeft       = "domain.left"
	// It goes on for another year, as somebody asked for that, or by itself.
	ActionDomainRenewAsked = "domain.renewal_asked"
	ActionDomainRenewed    = "domain.renewed"
	// It ran out, was had back, or is gone for good.
	ActionDomainRanOut = "domain.ran_out"
	ActionDomainBack   = "domain.had_back"
	ActionDomainGone   = "domain.gone"
	// The staff do not want to have it back, and ended its contract.
	ActionDomainGivenUp = "domain.given_up"
	// It went back to its registry before its year was over, or the registry did not take it.
	ActionDomainWentBack = "domain.went_back"
	ActionDomainNotTaken = "domain.not_taken_back"
	// One that moves here waits for its owners, goes on, or stays where it is (then it is lost).
	ActionDomainMoveStopped = "domain.move_stopped"
	ActionDomainMoveAgain   = "domain.move_again"
	// One that was in the host's account already.
	ActionDomainGiven                = "domain.given"
	ActionDomainRenewals             = "domain.renewals_changed"
	ActionDomainSeen                 = "domain.notice_seen"
	ActionGatewayKeyReplaced         = "billing.gateway_key_replaced"
	ActionGatewayDisconnected        = "billing.gateway_disconnected"
	ActionGatewayTrial               = "billing.gateway_trial_set"
	ActionLostPaymentPlaced          = "billing.lost_payment_placed"
	ActionUsTaxesSet                 = "billing.us_taxes_set"
	ActionGivenBack                  = "billing.given_back"
	ActionLateRules                  = "billing.late_rules_saved"
	ActionLateLetter                 = "billing.late_letter"
	ActionMoreTime                   = "billing.more_time"
	ActionLeftOut                    = "billing.left_out"
	ActionTransfersBooked            = "billing.transfers_booked"
	ActionLateEnded                  = "billing.late_ended"
	ActionRemovalRules               = "billing.removal_rules_saved"
	ActionEndedKept                  = "billing.ended_project_kept"
	ActionFraudWarned                = "billing.fraud_warned"
	ActionFraudLetGo                 = "billing.fraud_let_go"
	ActionFraudEnded                 = "billing.fraud_ended"
	ActionDisputeOpened              = "billing.dispute_opened"
	ActionDisputeClosed              = "billing.dispute_closed"
	ActionWayKept                    = "billing.way_kept"
	ActionWayRemoved                 = "billing.way_removed"
	ActionPersonInvited              = "people.invited"
	ActionPersonRoleChanged          = "people.role_changed"
	ActionPersonRemoved              = "people.removed"
	ActionPersonLeft                 = "people.left"
	ActionMemberRoleChanged          = "team.member_role_changed"
	ActionMemberRemoved              = "team.member_removed"
	ActionRecoveryLinkIssued         = "recovery.link_issued"
	ActionRecoveryCompleted          = "recovery.completed"
	ActionRecoveryRequested          = "recovery.requested"
	ActionAddressConfirmed           = "account.address_confirmed"
	ActionEmailRecoverySet           = "customer.email_recovery_set"
	ActionLookBegan                  = "customer.look_began"
	ActionLookEnded                  = "customer.look_ended"
	ActionJobRetried                 = "jobs.job_retried"
	ActionJobCancelled               = "jobs.job_cancelled"
	ActionJoinTokenCreated           = "nodes.join_token_created" //nolint:gosec // an action name, not a credential
	ActionJoinTokenCancelled         = "nodes.join_token_cancelled"
	ActionNodeEnrolled               = "nodes.node_enrolled"
	ActionNodeRemoved                = "nodes.node_removed"
	ActionFirewallChanged            = "nodes.firewall_changed"
	ActionInsideChanged              = "nodes.inside_changed"
	ActionAccountDeleted             = "account.deleted"
	ActionReportReceived             = "reports.received"
	ActionReportDecided              = "reports.decided"
	ActionReportContactsSaved        = "reports.contacts_saved"
	ActionTicketDeleted              = "support.ticket_deleted"
	ActionSupportSettingsSaved       = "support.settings_saved"
	ActionHelpPagePublished          = "answers.page_published"
	ActionHelpPageHidden             = "answers.page_hidden"
	ActionHelpPageChanged            = "answers.page_changed"
	ActionHelpPageDeleted            = "answers.page_deleted"
	ActionNewsSaved                  = "answers.news_saved"
	ActionNewsDeleted                = "answers.news_deleted"
	ActionNewsEmailed                = "answers.news_emailed"
	ActionStatusSettingsSaved        = "answers.status_settings_saved"
	ActionStatusSaved                = "answers.status_saved"
	ActionStatusSaid                 = "answers.status_said"
	ActionStatusJudged               = "answers.status_judged"
	ActionStatusDeleted              = "answers.status_deleted"
	ActionStatusEmailed              = "answers.status_emailed"
	ActionStatusPlaceConnected       = "answers.status_place_connected"
	ActionStatusPlaceDisconnected    = "answers.status_place_disconnected"
	ActionTicketsJoined              = "support.tickets_joined"
	ActionTicketSecretRead           = "support.secret_read"
	ActionTicketCustomerSet          = "support.ticket_customer_set"
	ActionSupportMailboxConnected    = "support.mailbox_connected"
	ActionSupportMailboxDisconnected = "support.mailbox_disconnected"
	ActionSupportSenderRefused       = "support.sender_refused"
	ActionSupportSenderAccepted      = "support.sender_accepted"
	ActionNodeRestarted              = "nodes.node_restarted"
	ActionQuotasChanged              = "nodes.quotas_changed"
	ActionSpamFilterChanged          = "nodes.spam_filter_changed"
	ActionQueuedMailDeleted          = "nodes.queued_mail_deleted"
	ActionMailboxOpened              = "hosting.mailbox_opened"
	ActionGuardChanged               = "guard.changed"
	ActionDailyLookChanged           = "updates.daily_look_changed"
	ActionUpdateStarted              = "updates.install_started"
	ActionUpdateEnded                = "updates.install_ended"
	ActionBanLifted                  = "guard.ban_lifted"
	ActionAccountCreated             = "hosting.account_created"
	ActionAccountUpdated             = "hosting.account_updated"
	ActionAccountRemoved             = "hosting.account_removed"
	ActionAccountLeaving             = "hosting.account_removal_started"
	ActionAccountKept                = "hosting.account_kept"
	ActionAccountSuspended           = "hosting.account_suspended"
	ActionAccountResumed             = "hosting.account_resumed"
	ActionSiteCreated                = "hosting.site_created"
	ActionSiteRemoved                = "hosting.site_removed"
	ActionSitePutBack                = "hosting.site_put_back"
	ActionSiteUpdated                = "hosting.site_updated"
	ActionSiteLocked                 = "hosting.site_locked"
	ActionSiteUnlocked               = "hosting.site_unlocked"
	ActionSiteCacheChanged           = "hosting.site_cache_changed"
	ActionSiteRulesChanged           = "hosting.site_rules_changed"
	ActionAiChanged                  = "ai.changed"
	ActionAiUsesChanged              = "ai.uses_changed"
	ActionAiProposalDone             = "ai.proposal_done"
	ActionAdvicePutAway              = "advice.put_away"
	ActionAdviceTakenBack            = "advice.taken_back"
	ActionVirusScannerChanged        = "nodes.virus_scanner_changed"
	ActionFTPServerChanged           = "nodes.ftp_server_changed"
	ActionFileSetAside               = "hosting.file_set_aside"
	ActionFilePutBack                = "hosting.file_put_back"
	ActionFileOriginalBack           = "hosting.file_original_back"
	ActionFileAccepted               = "hosting.file_accepted"
	ActionFileUnaccepted             = "hosting.file_unaccepted"
	ActionSiteWatched                = "hosting.site_watched"
	ActionSiteSignInsLimited         = "hosting.site_sign_ins_limited"
	ActionLockedSiteOpened           = "hosting.locked_site_opened"
	ActionAppInstalled               = "hosting.app_installed"
	ActionSiteFilled                 = "hosting.site_filled"
	ActionAppInstallRetried          = "hosting.app_install_retried"
	ActionWordPressSignedIn          = "hosting.wordpress_signed_in"
	ActionWordPressUpdated           = "hosting.wordpress_updated"
	ActionWordPressCopied            = "hosting.wordpress_copied"
	ActionWordPressBrought           = "hosting.wordpress_brought"
	ActionWordPressTried             = "hosting.wordpress_tried"
	ActionWordPressCare              = "hosting.wordpress_care_changed"
	ActionWordPressUndone            = "hosting.wordpress_undone"
	ActionWordPressTurnedOff         = "hosting.wordpress_plugins_turned_off"
	ActionClosingHoles               = "hosting.closing_holes_changed"
	ActionWordPressMoved             = "hosting.wordpress_moved"
	ActionBackupStarted              = "backup.started"
	ActionBackupNightlyChanged       = "backup.nightly_changed"
	ActionBackupAccessShown          = "backup.access_shown"
	ActionBackupRestored             = "backup.restore_started"
	ActionBackupDownloaded           = "backup.download_started"
	ActionProjectRestored            = "backup.project_restore_started"
	ActionArchiveLooked              = "moves.archive_looked_into"
	ActionArchiveDeleted             = "moves.archive_deleted"
	ActionMoveStarted                = "moves.started"
	ActionMoveTriedAgain             = "moves.tried_again"
	ActionMoveGivenUp                = "moves.given_up"
	ActionMoveLive                   = "moves.went_live"
	ActionMoveCompared               = "moves.compared"
	ActionArchiveBrought             = "moves.archive_brought"
	ActionBringSettingsChanged       = "moves.bring_settings_changed"
	ActionComparisonAccepted         = "moves.comparison_accepted"
	ActionSwitchWanted               = "moves.switch_wanted"
	ActionSwitchCancelled            = "moves.switch_cancelled"
	ActionSwitchReady                = "moves.records_shortened"
	ActionSwitchedOver               = "moves.switched_over"
	ActionSwitchLedAgain             = "moves.led_again"
	ActionSwitchedBack               = "moves.switched_back"
	ActionSwitchFailed               = "moves.switch_failed"
	ActionSwitchesGoOn               = "moves.switches_go_on"
	ActionSwitchLetterSent           = "moves.letter_sent"
	ActionOldServerConnected         = "moves.old_server_connected"
	ActionOldServerConfirmed         = "moves.old_server_confirmed"
	ActionOldServerChanged           = "moves.old_server_changed"
	ActionOldServerForgotten         = "moves.old_server_forgotten"
	ActionAccountsQueued             = "moves.accounts_queued"
	ActionChangesQueued              = "moves.changes_queued"
	ActionProjectReleased            = "backup.project_released"
	ActionBackupsDeleting            = "backup.project_deletion_requested"
	ActionBackupsDeleted             = "backup.project_deleted"
	ActionOwnBackupStarted           = "backup.own_started"
	ActionRecoveryKitTaken           = "backup.recovery_kit_taken"
	ActionInnkeeperRestored          = "backup.innkeeper_restored"
	ActionDomainProven               = "hosting.domain_proven"
	ActionDomainTaken                = "hosting.domain_taken"
	ActionDomainAdded                = "hosting.domain_added"
	ActionDomainRemoved              = "hosting.domain_removed"
	ActionPathRouteAdded             = "hosting.path_route_added"
	ActionPathRouteRemoved           = "hosting.path_route_removed"
	ActionDatabaseCreated            = "hosting.database_created"
	ActionDatabaseRemoved            = "hosting.database_removed"
	ActionDatabaseUserCreated        = "hosting.database_user_created"
	ActionDatabaseUserRemoved        = "hosting.database_user_removed"
	ActionDatabaseGrantsChanged      = "hosting.database_grants_changed"
	ActionDatabasePasswordReset      = "hosting.database_password_reset" //nolint:gosec // an action name, not a credential
	ActionDatabaseToolOpened         = "hosting.database_tool_opened"
	ActionSSHKeyAdded                = "hosting.ssh_key_added"
	ActionSSHKeyRemoved              = "hosting.ssh_key_removed"
	ActionFTPAccountCreated          = "hosting.ftp_account_created"
	ActionFTPAccountChanged          = "hosting.ftp_account_changed"
	ActionFTPPasswordSet             = "hosting.ftp_password_set"
	ActionFTPAccountRemoved          = "hosting.ftp_account_removed"
	ActionFTPConnectionEnded         = "hosting.ftp_connection_ended"
	ActionTerminalOpened             = "hosting.terminal_opened"
	ActionTerminalClosed             = "hosting.terminal_closed"
	ActionFileWritten                = "hosting.file_written"
	ActionDirectoryMade              = "hosting.directory_made"
	ActionFileRenamed                = "hosting.file_renamed"
	ActionFileDeleted                = "hosting.file_deleted"
	ActionFileModeChanged            = "hosting.file_mode_changed"
	ActionFileUploaded               = "hosting.file_uploaded"
	ActionProcessCreated             = "hosting.process_created"
	ActionProcessUpdated             = "hosting.process_updated"
	ActionProcessRemoved             = "hosting.process_removed"
	ActionProcessStarted             = "hosting.process_started"
	ActionProcessStopped             = "hosting.process_stopped"
	ActionProcessRestarted           = "hosting.process_restarted"
	ActionProcessRun                 = "hosting.process_run"
	ActionProcessBuild               = "hosting.process_build"
	ActionProcessBuildStopped        = "hosting.process_build_stopped"
	ActionEnvironmentSet             = "hosting.environment_variable_set"
	ActionEnvironmentRemoved         = "hosting.environment_variable_removed"
	ActionContainerAppCreated        = "hosting.container_app_created"
	ActionContainerAppUpdated        = "hosting.container_app_updated"
	ActionContainerAppRemoved        = "hosting.container_app_removed"
	ActionContainerAppStarted        = "hosting.container_app_started"
	ActionContainerAppStopped        = "hosting.container_app_stopped"
	ActionContainerAppRestarted      = "hosting.container_app_restarted"
	ActionContainerImages            = "hosting.container_app_images_updated"
	ActionRegistryLoginSet           = "hosting.registry_login_set"
	ActionRegistryLoginRemoved       = "hosting.registry_login_removed"
	ActionSetupAnswersSaved          = "setup.answers_saved"
	ActionSetupSecretSet             = "setup.secret_set" //nolint:gosec // an action name, not a credential
	ActionSetupSecretCleared         = "setup.secret_cleared"
	ActionSetupFinished              = "setup.finished"
	ActionSetupProfileChanged        = "setup.profile_changed"
	ActionNodeRolesChanged           = "nodes.node_roles_changed"
)

// Event is one entry in the audit log.
type Event struct {
	Action      string
	ActorUserID *uuid.UUID
	ActorIP     *netip.Addr
	TargetType  string
	TargetID    string
	// Details holds extra facts. String values only, so the hash input is
	// the same before and after a round trip through the database.
	Details map[string]string
}

// genesis is the previous hash of the first event.
var genesis = make([]byte, sha256.Size)

// Append adds e to the log through q, which should belong to the transaction
// that makes the change e describes. It returns the new event's ID.
//
// An event about sales says of which firm: what a reseller sells is not for the host to read (ADR-0069).
func Append(ctx context.Context, q *db.Queries, now time.Time, e Event) (int64, error) {
	if e.Action == "" {
		return 0, errors.New("audit event without an action")
	}
	seller, err := sellerOf(ctx, q, e)
	if err != nil {
		return 0, fmt.Errorf("find out of whose sales an audit event is: %w", err)
	}
	if err := q.LockAuditLog(ctx); err != nil {
		return 0, fmt.Errorf("lock audit log: %w", err)
	}
	prev, err := q.LastAuditHash(ctx)
	if store.IsNotFound(err) {
		prev = genesis
	} else if err != nil {
		return 0, fmt.Errorf("read last audit hash: %w", err)
	}

	details, err := json.Marshal(nonNil(e.Details))
	if err != nil {
		return 0, err
	}
	var ip *netip.Addr
	if e.ActorIP != nil && e.ActorIP.IsValid() {
		a := e.ActorIP.Unmap()
		ip = &a
	}
	occurred := now.UTC().Truncate(time.Microsecond) // PostgreSQL's precision
	r := record{
		occurredAt: occurred,
		actor:      e.ActorUserID,
		ip:         ip,
		action:     e.Action,
		targetType: e.TargetType,
		targetID:   e.TargetID,
		details:    details,
	}
	id, err := q.InsertAuditEvent(ctx, db.InsertAuditEventParams{
		OccurredAt:  occurred,
		ActorUserID: e.ActorUserID,
		ActorIp:     ip,
		Action:      e.Action,
		TargetType:  e.TargetType,
		TargetID:    e.TargetID,
		Details:     details,
		PrevHash:    prev,
		Hash:        r.hash(prev),
		SellerID:    seller,
	})
	if err != nil {
		return 0, fmt.Errorf("write audit event: %w", err)
	}
	return id, nil
}

// sold are the kinds of targets of events about sales, as the query SellersOf has them.
var sold = map[string]string{
	"seller": "seller", "customer": "customer", "product": "product", "invoice": "invoice", "order": "order", "voucher": "voucher", "terms": "terms",
	"tax_rate": "tax_rate", "price_change": "price_change", "cancellation": "cancellation", "withdrawal": "withdrawal", "unwelcome": "unwelcome",
	"payment_service": "payment_service", "hosting_account": "project", "subscription": "subscription",
}

// sellerOf is the firm of whose sales an event is: the one that the call is about, or else that of its target.
// Nil for all others, and for what is not there any more.
func sellerOf(ctx context.Context, q *db.Queries, e Event) (*uuid.UUID, error) {
	if !strings.HasPrefix(e.Action, "sales.") && !strings.HasPrefix(e.Action, "billing.") && !strings.HasPrefix(e.Action, "shop.") {
		return nil, nil //nolint:nilnil // it is about something else, which is no error
	}
	if id, ok := auth.SellerFrom(ctx); ok {
		return &id, nil
	}
	id, err := uuid.Parse(e.TargetID)
	kind := sold[e.TargetType]
	if err != nil || kind == "" {
		return nil, nil //nolint:nilnil,nilerr // as above
	}
	rows, err := q.SellersOf(ctx, db.SellersOfParams{Kind: kind, Ids: []uuid.UUID{id}})
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return &rows[0].SellerID, nil
}

// BrokenChainError reports the first event whose hash does not match.
type BrokenChainError struct {
	EventID int64
	Reason  string
}

func (e *BrokenChainError) Error() string {
	return fmt.Sprintf("audit log is broken at event %d: %s", e.EventID, e.Reason)
}

// Verify checks the whole chain and returns the number of events checked.
// If the chain is broken, the error is a *BrokenChainError.
func Verify(ctx context.Context, q *db.Queries) (int64, error) {
	const page = 1000
	prev := genesis
	var after, count int64
	for {
		events, err := q.ListAuditEvents(ctx, db.ListAuditEventsParams{AfterID: after, MaxCount: page})
		if err != nil {
			return count, fmt.Errorf("read audit events: %w", err)
		}
		for _, ev := range events {
			if string(ev.PrevHash) != string(prev) {
				return count, &BrokenChainError{ev.ID, "it does not link to the event before it"}
			}
			details, err := canonicalDetails(ev.Details)
			if err != nil {
				return count, &BrokenChainError{ev.ID, "its details are not valid"}
			}
			r := record{
				occurredAt: ev.OccurredAt,
				actor:      ev.ActorUserID,
				ip:         ev.ActorIp,
				action:     ev.Action,
				targetType: ev.TargetType,
				targetID:   ev.TargetID,
				details:    details,
			}
			if string(r.hash(prev)) != string(ev.Hash) {
				return count, &BrokenChainError{ev.ID, "its content does not match its hash"}
			}
			prev, after = ev.Hash, ev.ID
			count++
		}
		if len(events) < page {
			return count, nil
		}
	}
}

type record struct {
	occurredAt time.Time
	actor      *uuid.UUID
	ip         *netip.Addr
	action     string
	targetType string
	targetID   string
	details    []byte
}

// hash returns SHA-256 over prev and every field, each prefixed with its
// length so that no two different events produce the same input.
func (r record) hash(prev []byte) []byte {
	h := sha256.New()
	put := func(b []byte) { writeField(h, b) }
	put([]byte("innkeeper-audit-v1"))
	put(prev)
	put([]byte(r.occurredAt.UTC().Format(time.RFC3339Nano)))
	if r.actor != nil {
		put([]byte(r.actor.String()))
	} else {
		put(nil)
	}
	if r.ip != nil {
		put([]byte(r.ip.String()))
	} else {
		put(nil)
	}
	put([]byte(r.action))
	put([]byte(r.targetType))
	put([]byte(r.targetID))
	put(r.details)
	return h.Sum(nil)
}

func writeField(h hash.Hash, b []byte) {
	var n [4]byte
	binary.BigEndian.PutUint32(n[:], uint32(len(b))) //nolint:gosec // fields are far below 4 GiB
	h.Write(n[:])
	h.Write(b)
}

// canonicalDetails re-encodes details read from the database exactly as
// Append encoded them.
func canonicalDetails(stored []byte) ([]byte, error) {
	var m map[string]string
	if err := json.Unmarshal(stored, &m); err != nil {
		return nil, err
	}
	return json.Marshal(nonNil(m))
}

func nonNil(m map[string]string) map[string]string {
	if m == nil {
		return map[string]string{}
	}
	return m
}
