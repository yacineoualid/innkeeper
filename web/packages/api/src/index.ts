// SPDX-License-Identifier: Apache-2.0

import type { Interceptor, Transport } from "@connectrpc/connect";
import { createConnectTransport } from "@connectrpc/connect-web";

export * from "./gen/innkeeper/advice/v1/advice_pb.ts";
export * from "./gen/innkeeper/ai/v1/ai_pb.ts";
export * from "./gen/innkeeper/ai/v1/desk_pb.ts";
export * from "./gen/innkeeper/audit/v1/audit_pb.ts";
export * from "./gen/innkeeper/backup/v1/backup_pb.ts";
export * from "./gen/innkeeper/billing/v1/ahead_pb.ts";
export * from "./gen/innkeeper/billing/v1/bank_pb.ts";
export * from "./gen/innkeeper/billing/v1/books_pb.ts";
export * from "./gen/innkeeper/billing/v1/cancellations_pb.ts";
export * from "./gen/innkeeper/billing/v1/changes_pb.ts";
export * from "./gen/innkeeper/billing/v1/endings_pb.ts";
export * from "./gen/innkeeper/billing/v1/fraud_pb.ts";
export * from "./gen/innkeeper/billing/v1/gateway_pb.ts";
export * from "./gen/innkeeper/billing/v1/invoices_pb.ts";
export * from "./gen/innkeeper/billing/v1/late_pb.ts";
export * from "./gen/innkeeper/billing/v1/numbers_pb.ts";
export * from "./gen/innkeeper/billing/v1/pay_pb.ts";
export * from "./gen/innkeeper/billing/v1/payments_pb.ts";
export * from "./gen/innkeeper/billing/v1/pricechanges_pb.ts";
export * from "./gen/innkeeper/billing/v1/renewals_pb.ts";
export * from "./gen/innkeeper/billing/v1/settings_pb.ts";
export * from "./gen/innkeeper/billing/v1/ways_pb.ts";
export * from "./gen/innkeeper/billing/v1/withdrawals_pb.ts";
export * from "./gen/innkeeper/brand/v1/brand_pb.ts";
export * from "./gen/innkeeper/customer/v1/customer_pb.ts";
export * from "./gen/innkeeper/domain/v1/domains_pb.ts";
export * from "./gen/innkeeper/domain/v1/holder_pb.ts";
export * from "./gen/innkeeper/domain/v1/own_pb.ts";
export * from "./gen/innkeeper/domain/v1/registrars_pb.ts";
export * from "./gen/innkeeper/domain/v1/tlds_pb.ts";
export * from "./gen/innkeeper/elsewhere/v1/elsewhere_pb.ts";
export * from "./gen/innkeeper/find/v1/find_pb.ts";
export * from "./gen/innkeeper/firewall/v1/firewall_pb.ts";
export * from "./gen/innkeeper/guard/v1/guard_pb.ts";
export * from "./gen/innkeeper/hosting/v1/catalog_pb.ts";
export * from "./gen/innkeeper/hosting/v1/containers_pb.ts";
export * from "./gen/innkeeper/hosting/v1/databases_pb.ts";
export * from "./gen/innkeeper/hosting/v1/file_checks_pb.ts";
export * from "./gen/innkeeper/hosting/v1/files_pb.ts";
export * from "./gen/innkeeper/hosting/v1/ftp_pb.ts";
export * from "./gen/innkeeper/hosting/v1/hosting_pb.ts";
export * from "./gen/innkeeper/hosting/v1/mail_pb.ts";
export * from "./gen/innkeeper/hosting/v1/mailserver_pb.ts";
export * from "./gen/innkeeper/hosting/v1/name_servers_pb.ts";
export * from "./gen/innkeeper/hosting/v1/places_pb.ts";
export * from "./gen/innkeeper/hosting/v1/processes_pb.ts";
export * from "./gen/innkeeper/hosting/v1/site_addresses_pb.ts";
export * from "./gen/innkeeper/hosting/v1/sites_pb.ts";
export * from "./gen/innkeeper/hosting/v1/ssh_pb.ts";
export * from "./gen/innkeeper/hosting/v1/terminal_pb.ts";
export * from "./gen/innkeeper/hosting/v1/wordpress_pb.ts";
export * from "./gen/innkeeper/hosting/v1/zones_pb.ts";
export * from "./gen/innkeeper/identity/v1/account_pb.ts";
export * from "./gen/innkeeper/identity/v1/identity_pb.ts";
export * from "./gen/innkeeper/identity/v1/invitation_pb.ts";
export * from "./gen/innkeeper/identity/v1/leaving_pb.ts";
export * from "./gen/innkeeper/identity/v1/recovery_pb.ts";
export * from "./gen/innkeeper/jobs/v1/jobs_pb.ts";
export * from "./gen/innkeeper/lately/v1/lately_pb.ts";
export * from "./gen/innkeeper/monitor/v1/monitor_pb.ts";
export * from "./gen/innkeeper/moves/v1/bring_pb.ts";
export * from "./gen/innkeeper/moves/v1/moves_pb.ts";
export * from "./gen/innkeeper/moves/v1/old_servers_pb.ts";
export * from "./gen/innkeeper/moves/v1/switches_pb.ts";
export * from "./gen/innkeeper/need/v1/need_pb.ts";
export * from "./gen/innkeeper/node/v1/node_pb.ts";
export * from "./gen/innkeeper/notice/v1/notice_pb.ts";
export * from "./gen/innkeeper/options/v1/options_pb.ts";
export * from "./gen/innkeeper/plan/v1/plan_pb.ts";
export * from "./gen/innkeeper/program/v1/hooks_pb.ts";
export * from "./gen/innkeeper/program/v1/program_pb.ts";
export * from "./gen/innkeeper/quota/v1/quota_pb.ts";
export * from "./gen/innkeeper/report/v1/report_pb.ts";
export * from "./gen/innkeeper/sales/v1/buyers_pb.ts";
export * from "./gen/innkeeper/sales/v1/foot_pb.ts";
export * from "./gen/innkeeper/sales/v1/money_pb.ts";
export * from "./gen/innkeeper/sales/v1/products_pb.ts";
export * from "./gen/innkeeper/sales/v1/seller_pb.ts";
export * from "./gen/innkeeper/sales/v1/subscriptions_pb.ts";
export * from "./gen/innkeeper/sales/v1/taxes_pb.ts";
export * from "./gen/innkeeper/sales/v1/terms_pb.ts";
export * from "./gen/innkeeper/sales/v1/vouchers_pb.ts";
export * from "./gen/innkeeper/setup/v1/setup_pb.ts";
export * from "./gen/innkeeper/shop/v1/again_pb.ts";
export * from "./gen/innkeeper/shop/v1/domains_pb.ts";
export * from "./gen/innkeeper/shop/v1/orders_pb.ts";
export * from "./gen/innkeeper/shop/v1/shop_pb.ts";
export * from "./gen/innkeeper/support/v1/beside_pb.ts";
export * from "./gen/innkeeper/support/v1/desk_pb.ts";
export * from "./gen/innkeeper/support/v1/files_pb.ts";
export * from "./gen/innkeeper/support/v1/help_pb.ts";
export * from "./gen/innkeeper/support/v1/mailbox_pb.ts";
export * from "./gen/innkeeper/support/v1/numbers_pb.ts";
export * from "./gen/innkeeper/system/v1/system_pb.ts";
export * from "./gen/innkeeper/team/v1/team_pb.ts";
export * from "./gen/innkeeper/update/v1/update_pb.ts";

/** Path under which the control plane serves its Connect services (ADR-0002). */
export const RPC_PATH = "/rpc";

/**
 * Creates a transport for the Innkeeper API. In the browser the default base
 * URL is the page's own origin, so cookies and the same-origin policy apply.
 * Interceptors see each call and its answer.
 *
 * Every call is a POST, also one that changes nothing. A GET would carry the
 * request in its address: names, email addresses and whatever somebody looks
 * for. Addresses are kept in the logs of all that stands in between.
 */
export function createTransport(
  baseUrl: string = RPC_PATH,
  interceptors: Interceptor[] = [],
): Transport {
  return createConnectTransport({ baseUrl, interceptors });
}
export * from "./gen/innkeeper/answers/v1/news_pb.ts";
export * from "./gen/innkeeper/answers/v1/pages_pb.ts";
export * from "./gen/innkeeper/answers/v1/status_pb.ts";
export * from "./gen/innkeeper/oldbilling/v1/old_billing_pb.ts";
export * from "./gen/innkeeper/reseller/v1/reseller_pb.ts";
