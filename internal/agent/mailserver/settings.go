// SPDX-License-Identifier: AGPL-3.0-only

package mailserver

import (
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/hosting/post"
	"github.com/yacineoualid/innkeeper/internal/maild"
)

const header = "# Written by innkeeper-agent (ADR-0037); changes here are overwritten.\n"

// Dovecot says which of a mailbox's passwords fitted: PasswordUsed is the name of the
// event in its log, and PasswordsName begins the name of each file of passwords, which
// ends with its number.
const (
	PasswordUsed  = "auth_passdb_request_finished" //nolint:gosec // the name of an event
	PasswordsName = "innkeeper-"
)

const (
	mainFile     = "/etc/postfix/main.cf"
	masterFile   = "/etc/postfix/master.cf"
	relayFile    = "/etc/postfix/innkeeper-relay"
	hideFile     = "/etc/postfix/innkeeper-signed-in"
	dovecotFile  = "/etc/dovecot/dovecot.conf"
	accountsDir  = "/etc/dovecot/innkeeper"
	usersFile    = accountsDir + "/users"
	passwordFile = accountsDir + "/passwords."
	tlsDir       = "/etc/innkeeper/mail/tls"
	certFile     = tlsDir + "/cert.pem"
	keyFile      = tlsDir + "/key.pem"
)

// MaxMessage is how large a message may be, as it is on the way: a file in it
// grows by a third.
const MaxMessage = 50 << 20

// mainConf is Postfix's settings. All tables are ik-mail's.
func mainConf(lay layout, s Settings, ipv6 bool) string {
	table := func(name string) string { return "socketmap:unix:innkeeper/" + maild.TablesSocket + ":" + name }
	relay := "relayhost =\n"
	if r := s.Relay; r != nil {
		// Its name may be in /etc/hosts alone, as with Innkeeper's own emails.
		relay = "relayhost = " + r.at() + "\nsmtp_host_lookup = dns, native\n"
		if r.User != "" {
			relay += `smtp_sasl_auth_enable = yes
smtp_sasl_password_maps = texthash:` + relayFile + `
smtp_sasl_security_options = noanonymous
smtp_sasl_tls_security_options = noanonymous
`
		}
		// On such a port, TLS begins at once.
		if strings.HasSuffix(strconv.Itoa(int(r.Port)), "465") {
			relay += "smtp_tls_wrappermode = yes\n"
		}
	}
	// Without IPv6, each of its programs would complain of that.
	protocols := "ipv4"
	if ipv6 {
		protocols = "all"
	}
	// To the relay only over an encrypted connection to the right one, as with
	// Innkeeper's own emails: it gets a password, and everybody's mail.
	towards := "may"
	if s.Relay != nil {
		towards = "secure"
	}
	return header + `compatibility_level = ` + lay.level + `
myhostname = ` + s.Host + `
smtpd_banner = $myhostname ESMTP
biff = no

# Nobody has mail on the server itself: all of it is in the domains' mailboxes.
mydestination =
alias_maps =
alias_database =
local_transport = error:5.1.1 nobody has mail on this server itself
local_recipient_maps =

inet_interfaces = all
inet_protocols = ` + protocols + `
# The server itself, at each of its addresses: what runs in a container comes from
# another one than the rest.
mynetworks_style = host

virtual_mailbox_domains = ` + table(maild.TableDomains) + `
virtual_mailbox_maps = ` + table(maild.TableBoxes) + `
virtual_alias_maps = ` + table(maild.TableAddresses) + `
virtual_alias_domains =
virtual_transport = lmtp:unix:private/innkeeper-lmtp
sender_dependent_default_transport_maps = ` + table(maild.TableForwarded) + `
recipient_delimiter = +
propagate_unmatched_extensions =

# Who may send through here: the server's own programs, whom ik-mail knows by
# their users, and whoever signed in.
smtpd_relay_restrictions = permit_mynetworks, permit_sasl_authenticated,
  check_recipient_access ` + table(maild.TableAwaited) + `, reject_unauth_destination
smtpd_recipient_restrictions = reject_unauth_pipelining, reject_non_fqdn_recipient,
  check_policy_service unix:private/innkeeper-quota
smtpd_sender_restrictions = permit_mynetworks, reject_non_fqdn_sender
smtpd_helo_required = yes
smtpd_data_restrictions = reject_unauth_pipelining
smtpd_reject_unlisted_recipient = yes
disable_vrfy_command = yes
# With a line that does not end as it must, one message can hide another.
smtpd_forbid_bare_newline = yes
# The system's own reports, such as cron's. All others come over a connection,
# where ik-mail sees who they are.
authorized_submit_users = root
# Who writes to whom is nobody else's business.
authorized_mailq_users = root
authorized_flush_users = root

# ik-mail sees all that somebody here sends, and signs it.
smtpd_milters = unix:innkeeper/` + maild.FilterSocket + `
non_smtpd_milters =
milter_default_action = tempfail
milter_protocol = 6
milter_connect_macros = j {daemon_name} {daemon_addr} {daemon_port} v _
always_add_missing_headers = yes
local_header_rewrite_clients =

smtpd_sasl_type = dovecot
smtpd_sasl_path = private/innkeeper-auth
smtpd_sasl_security_options = noanonymous
smtpd_sasl_auth_enable = no
smtpd_tls_security_level = may
smtpd_tls_auth_only = yes
smtpd_tls_chain_files = ` + keyFile + `, ` + certFile + `
smtpd_tls_protocols = !SSLv2, !SSLv3
smtpd_tls_mandatory_protocols = !SSLv2, !SSLv3, !TLSv1, !TLSv1.1
smtpd_tls_loglevel = 1
smtpd_tls_received_header = yes
smtp_tls_security_level = ` + towards + `
smtp_tls_CAfile = ` + lay.roots + `
smtp_tls_loglevel = 1
smtp_tls_note_starttls_offer = yes
` + relay + `
message_size_limit = ` + strconv.Itoa(MaxMessage) + `
mailbox_size_limit = 0
smtpd_recipient_limit = 200
smtpd_client_auth_rate_limit = 30
maximal_queue_lifetime = 5d
bounce_queue_lifetime = 2d
delay_warning_time = 4h
notify_classes =
`
}

// hide leaves out from where somebody who signed in sent a message: whoever gets
// it need not know where the sender lives.
const hide = header + `/^Received: from .*[[:space:]]by ([^[:space:]]+ \(Postfix\) with E?SMTPS?A .*)$/ REPLACE Received: by $1
`

// masterConf is which of Postfix's programs run, and with what settings of their
// own.
func masterConf(lay layout, webmail bool) string {
	jail := "n"
	if lay.chroot {
		jail = "y"
	}
	var b strings.Builder
	b.WriteString(header)
	add := func(name, kind, private, unprivileged, chroot, wakeup, most, command string, options ...string) {
		fmt.Fprintf(&b, "%-15s %-5s %-7s %-7s %-7s %-7s %-7s %s\n", name, kind, private, unprivileged, chroot, wakeup, most, command)
		for _, o := range options {
			b.WriteString("  -o " + o + "\n")
		}
	}
	add("smtp", "inet", "n", "-", jail, "-", "-", "smtpd")
	// For mail programs. By number, as AlmaLinux and Ubuntu name port 465
	// differently.
	signedIn := []string{
		"syslog_name=postfix/submission", "smtpd_sasl_auth_enable=yes", "smtpd_tls_security_level=encrypt", "smtpd_helo_restrictions=",
		"smtpd_sender_restrictions=", "smtpd_recipient_restrictions=reject_non_fqdn_recipient", "cleanup_service_name=submitted",
	}
	add("465", "inet", "n", "-", jail, "-", "-", "smtpd", append(slices.Clone(signedIn),
		"smtpd_tls_wrappermode=yes", "smtpd_relay_restrictions=permit_sasl_authenticated,reject")...)
	// Projects' programs use 587 as well, without a password: they are known.
	own := slices.Clone(signedIn)
	own[2] = "smtpd_tls_security_level=may"
	add("587", "inet", "n", "-", jail, "-", "-", "smtpd", append(own,
		"smtpd_relay_restrictions=permit_mynetworks,permit_sasl_authenticated,reject")...)
	if webmail {
		// Webmail, which signs in as its visitor. The server needs no encryption to
		// itself.
		here := slices.Clone(signedIn)
		here[2] = "smtpd_tls_security_level=none"
		add("127.0.0.1:"+strconv.Itoa(post.WebmailSMTP), "inet", "n", "-", jail, "-", "-", "smtpd", append(here,
			"smtpd_tls_auth_only=no", "smtpd_relay_restrictions=permit_sasl_authenticated,reject")...)
	}
	add("pickup", "unix", "n", "-", jail, "60", "1", "pickup")
	add("cleanup", "unix", "n", "-", jail, "-", "0", "cleanup")
	add("submitted", "unix", "n", "-", jail, "-", "0", "cleanup", "syslog_name=postfix/submission", "header_checks=regexp:"+hideFile)
	add("qmgr", "unix", "n", "-", "n", "300", "1", "qmgr")
	add("tlsmgr", "unix", "-", "-", jail, "1000?", "1", "tlsmgr")
	add("rewrite", "unix", "-", "-", jail, "-", "-", "trivial-rewrite")
	for _, n := range []string{"bounce", "defer", "trace"} {
		add(n, "unix", "-", "-", jail, "-", "0", "bounce")
	}
	add("verify", "unix", "-", "-", jail, "-", "1", "verify")
	add("flush", "unix", "n", "-", jail, "1000?", "0", "flush")
	add("showq", "unix", "n", "-", jail, "-", "-", "showq")
	add("proxymap", "unix", "-", "-", "n", "-", "-", "proxymap")
	// To others over IPv4 only: most of them take mail from an IPv6 address only if
	// much more is right (ADR-0037, decision 19).
	add("smtp", "unix", "-", "-", jail, "-", "-", "smtp", "inet_protocols=ipv4")
	add("forward", "unix", "-", "-", jail, "-", "-", "smtp", "relayhost=", "smtp_tls_security_level=none", "smtp_tls_wrappermode=no", "smtp_sasl_auth_enable=no")
	add("relay", "unix", "-", "-", jail, "-", "-", "smtp", "inet_protocols=ipv4", "syslog_name=postfix/$service_name")
	add("error", "unix", "-", "-", jail, "-", "-", "error")
	add("retry", "unix", "-", "-", jail, "-", "-", "error")
	add("discard", "unix", "-", "-", jail, "-", "-", "discard")
	add("lmtp", "unix", "-", "-", jail, "-", "-", "lmtp")
	add("anvil", "unix", "-", "-", jail, "-", "1", "anvil")
	add("scache", "unix", "-", "-", jail, "-", "1", "scache")
	// What goes on from elsewhere to elsewhere comes in here a second time, to get
	// a sender of this server's. ik-mail lets nobody but Postfix in.
	add("127.0.0.1:"+strconv.Itoa(maild.ForwardedPort), "inet", "n", "-", jail, "-", "-", "smtpd",
		"syslog_name=postfix/forwarded", "cleanup_service_name=forwarded", "smtpd_relay_restrictions=permit_mynetworks,reject",
		"smtpd_recipient_restrictions=", "smtpd_sender_restrictions=", "smtpd_client_connection_count_limit=0", "smtpd_tls_security_level=none")
	add("forwarded", "unix", "n", "-", jail, "-", "0", "cleanup",
		"syslog_name=postfix/forwarded", "sender_canonical_maps=socketmap:unix:innkeeper/"+maild.TablesSocket+":"+maild.TableSenders,
		"sender_canonical_classes=envelope_sender", "virtual_alias_maps=", "always_add_missing_headers=no")
	return b.String()
}

// dovecotConf is Dovecot's settings. It knows the mailboxes from files, one for
// each password that a mailbox can have.
func dovecotConf(s Settings, ipv6 bool) string {
	first, last := mailUsers()
	var passwords strings.Builder
	for n := range post.MaxPasswords {
		fmt.Fprintf(&passwords, "passdb {\n  name = %s%d\n  driver = passwd-file\n  args = username_format=%%Lu %s%d\n}\n", PasswordsName, n+1, passwordFile, n+1)
	}
	protocols, imapPort, webmail := "imap pop3 lmtp", 0, ""
	if s.Webmail {
		protocols, imapPort = "imap pop3 lmtp sieve", post.WebmailIMAP
		// Those that the panel made, to open a mailbox without its own.
		passwords.WriteString("passdb {\n  name = " + PasswordsName + "opened\n  driver = passwd-file\n  args = username_format=%Lu " + openedPasswords + "\n}\n")
		webmail = `# Webmail changes a mailbox's rules by it (ADR-0039). Nobody else reaches it.
service managesieve-login {
  inet_listener sieve {
    address = 127.0.0.1
    port = ` + strconv.Itoa(post.WebmailSieve) + `
  }
}
`
	}
	contact := s.Contact
	if contact == "" {
		contact = "postmaster@" + s.Host
	}
	// It does not start if it is told to listen where the kernel has nothing.
	listen := "*"
	if ipv6 {
		listen += ", ::"
	}
	return header + `protocols = ` + protocols + `
listen = ` + listen + `
login_greeting = Ready.
hostname = ` + s.Host + `
postmaster_address = ` + contact + `
# An answer while somebody is away goes out as all other mail does: ik-mail sees it.
submission_host = 127.0.0.1:25
log_path = syslog
syslog_facility = mail

ssl = required
ssl_cert = <` + certFile + `
ssl_key = <` + keyFile + `
ssl_min_protocol = TLSv1.2
disable_plaintext_auth = yes
auth_mechanisms = plain login
auth_username_format = %Lu
auth_failure_delay = 2 secs
auth_verbose = no

first_valid_uid = ` + strconv.Itoa(first) + `
last_valid_uid = ` + strconv.Itoa(last) + `
first_valid_gid = ` + strconv.Itoa(first) + `
last_valid_gid = ` + strconv.Itoa(last) + `
mail_location = maildir:~/Maildir
mail_plugins = quota
recipient_delimiter = +
mailbox_list_index = yes
# What is written is on the disk before anybody hears that it is.
mail_fsync = optimized

` + passwords.String() + `userdb {
  driver = passwd-file
  args = username_format=%Lu ` + usersFile + `
}
namespace inbox {
  inbox = yes
  separator = /
  mailbox Drafts {
    special_use = \Drafts
    auto = subscribe
  }
  mailbox Sent {
    special_use = \Sent
    auto = subscribe
  }
  mailbox Junk {
    special_use = \Junk
    auto = subscribe
    autoexpunge = 30d
  }
  mailbox Trash {
    special_use = \Trash
    auto = subscribe
  }
  mailbox Archive {
    special_use = \Archive
    auto = create
  }
}
# Dovecot leaves some of its sockets open to all programs of the server. Whoever gets
# at the first one can put mail into any mailbox, past everything that looks at it.
service lmtp {
  unix_listener lmtp {
    mode = 0
  }
  unix_listener ` + queue + `/private/innkeeper-lmtp {
    user = postfix
    group = postfix
    mode = 0600
  }
}
service indexer {
  unix_listener indexer {
    mode = 0600
  }
}
service imap-urlauth-login {
  unix_listener imap-urlauth {
    mode = 0
  }
}
# By itself, Dovecot lets everybody wait who comes from an address with wrong passwords. All
# of webmail comes from the server's own. Guard bans who guesses from elsewhere, and the
# edge who guesses in webmail.
service anvil {
  unix_listener anvil-auth-penalty {
    mode = 0
  }
}

service auth {
  unix_listener auth-userdb {
    mode = 0600
  }
  unix_listener ` + queue + `/private/innkeeper-auth {
    user = postfix
    group = postfix
    mode = 0600
  }
}
# Which password somebody signed in with, for the panel, which says of each on which day
# it was last used. Who takes one back knows then whether somebody still needs it.
event_exporter innkeeper {
  format = json
  format_args = time-rfc3339
  transport = log
}
metric innkeeper_password_used {
  exporter = innkeeper
  exporter_include = name fields
  filter = event=` + PasswordUsed + ` AND result=ok
  fields = user passdb_name
}
service quota-status {
  executable = quota-status -p postfix
  unix_listener ` + queue + `/private/innkeeper-quota {
    user = postfix
    mode = 0600
  }
  client_limit = 1
}
# Only encrypted from the first byte on (ADR-0037, decision 3). A few processes
# hold all connections, and programs that only wait need none of their own.
service imap-login {
  service_count = 0
  client_limit = 2000
  process_min_avail = 2
  # For webmail alone: the server itself needs no encryption to itself (ADR-0039).
  inet_listener imap {
    address = 127.0.0.1
    port = ` + strconv.Itoa(imapPort) + `
  }
}
` + webmail + `service pop3-login {
  service_count = 0
  client_limit = 500
  inet_listener pop3 {
    port = 0
  }
}
imap_hibernate_timeout = 5s
service imap {
  process_limit = 1024
  unix_listener imap-master {
    user = $default_internal_user
  }
  extra_groups = $default_internal_group
}
service imap-hibernate {
  unix_listener imap-hibernate {
    mode = 0660
    group = $default_internal_group
  }
}
protocol imap {
  mail_max_userip_connections = 50
  mail_plugins = $mail_plugins imap_quota imap_sieve
}
protocol lmtp {
  mail_plugins = $mail_plugins sieve
}
protocol pop3 {
  mail_max_userip_connections = 10
}
plugin {
  quota = count:User quota
  quota_vsizes = yes
  # The last message may go a little over, so that a full mailbox still takes a
  # short one while it is being emptied.
  quota_grace = 10%%
  quota_status_success = DUNNO
  quota_status_nouser = DUNNO
  quota_status_overquota = "552 5.2.2 This mailbox is full"

  # What goes where in a mailbox (ADR-0038). Whoever moves messages into Junk, or
  # out of it, teaches the spam filter.
  # After that, the mailbox's own rules, which are written in webmail. They send nothing
  # on and refuse nothing: addresses that lead elsewhere are made in the panel (ADR-0039).
  sieve = file:~/own-rules;active=~/own-rules.active
  sieve_extensions = -reject -enotify -editheader
  sieve_max_redirects = 0
  sieve_quota_max_scripts = 20
  sieve_quota_max_storage = 1M
  sieve_vacation_min_period = 1d
  sieve_vacation_default_period = 3d
  sieve_plugins = sieve_imapsieve sieve_extprograms
  # ik-mail listens there. The folder is relative to Dovecot's own, /run/dovecot.
  sieve_pipe_socket_dir = ../` + filepath.Base(maild.LearnDir) + `
  sieve_global_extensions = +vnd.dovecot.pipe
  imapsieve_mailbox1_name = Junk
  imapsieve_mailbox1_causes = COPY APPEND
  imapsieve_mailbox1_before = file:` + learnSpam + compiled + `
  imapsieve_mailbox2_name = *
  imapsieve_mailbox2_from = Junk
  imapsieve_mailbox2_causes = COPY
  imapsieve_mailbox2_before = file:` + learnGood + compiled + `
}
`
}

// accounts are Dovecot's files: who has which mailbox, and one file for the first
// passwords, one for the second, and so on.
func accounts(s Settings) (users string, passwords [post.MaxPasswords]string) {
	var u strings.Builder
	var p [post.MaxPasswords]strings.Builder
	for _, d := range s.Domains {
		id, err := post.UserID(d.UID)
		if err != nil {
			continue // Settings.check says so
		}
		for _, b := range d.Boxes {
			address := b.Name + "@" + d.Name
			fmt.Fprintf(&u, "%s::%d:%d::%s::userdb_quota_rule=*:bytes=%d userdb_sieve_before=file:%s%s\n", address, id, id, folder(d.Account, b.ID), b.Size, ruleFile(b.ID), compiled)
			if d.Closed {
				continue // mail comes in, and no password fits
			}
			for n, h := range b.Passwords[:min(len(b.Passwords), post.MaxPasswords)] {
				fmt.Fprintf(&p[n], "%s:%s\n", address, h)
			}
		}
	}
	for n := range p {
		passwords[n] = p[n].String()
	}
	return u.String(), passwords
}

// StoreDir has all mail, one folder for each project and in it one for each
// mailbox, by its ID. It is on the disk of the homes, where projects are held to
// their space, and no project's programs can enter it.
const StoreDir = "/home/.innkeeper/mail"

// Folder is where a project's mail is.
func Folder(project string) string { return filepath.Join(StoreDir, project) }

func folder(project, box string) string { return filepath.Join(StoreDir, project, box) }

func mailUsers() (first, last int) {
	a, _ := post.UserID(account.MinUID)
	b, _ := post.UserID(account.MaxUID)
	return int(a), int(b)
}
