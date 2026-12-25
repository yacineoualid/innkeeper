#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
# Trial for ADR-0037: Postfix and Dovecot as Innkeeper would set them up, on a new machine that
# holds nothing else. Run as root in this folder.
set -e
cd "$(dirname "$0")"; HERE=$PWD; AT=$(hostname -I | cut -d" " -f1)
if command -v apt-get >/dev/null; then
  CHROOT=y LEVEL=3.6 CERT=/etc/ssl/ik-trial
  command -v dovecot >/dev/null || { echo "postfix postfix/main_mailer_type select No configuration" | debconf-set-selections; DEBIAN_FRONTEND=noninteractive apt-get install -yq --no-install-recommends postfix dovecot-core dovecot-imapd dovecot-pop3d dovecot-lmtpd dovecot-sieve >/dev/null; }
else
  CHROOT=n LEVEL=2 CERT=/etc/pki/ik-trial
  command -v dovecot >/dev/null || dnf install -yq postfix dovecot dovecot-pigeonhole python3 >/dev/null
fi
grep -q " mail.host.test" /etc/hosts || echo "$AT mail.host.test" >>/etc/hosts
useradd -M -u 100000 -s /usr/sbin/nologin alice 2>/dev/null || true; useradd -M -u 100001 -s /usr/sbin/nologin bob 2>/dev/null || true
id alice; H=mail.host.test
mkdir -p $CERT; [ -f cert.pem ] || openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -keyout key.pem -out cert.pem -days 30 -subj /CN=$H -addext "subjectAltName=DNS:$H" 2>/dev/null
cp key.pem cert.pem $CERT/
cat > world.json <<'W'
{"domains": {"a.test": {"project": "alice", "boxes": ["anna","full"], "forward": {"info": ["anna@a.test"], "out": ["x@out.test"], "both": ["anna@a.test","x@out.test"]}, "rest": "anna@a.test"},
             "b.test": {"project": "bob", "boxes": ["bert"], "forward": {}, "rest": null}},
 "uids": {"100000": "alice", "100001": "bob", "0": "system"}}
W
cat > /etc/postfix/main.cf <<C
compatibility_level = $LEVEL
myhostname = $H
mydestination =
inet_interfaces = all
inet_protocols = ipv4
mynetworks = 127.0.0.0/8
alias_maps =
alias_database =
local_transport = error:nobody has mail on this server itself
virtual_mailbox_domains = socketmap:unix:ik/tables:domains
virtual_mailbox_maps = socketmap:unix:ik/tables:boxes
virtual_alias_maps = socketmap:unix:ik/tables:aliases
virtual_alias_domains =
virtual_transport = lmtp:unix:private/ik-lmtp
sender_dependent_default_transport_maps = socketmap:unix:ik/tables:route
smtpd_relay_restrictions = permit_mynetworks, reject_unauth_destination
smtpd_recipient_restrictions = reject_unauth_pipelining, check_policy_service unix:ik/policy, check_policy_service unix:private/ik-quota
smtpd_helo_required = yes
smtpd_tls_security_level = may
smtpd_tls_chain_files = $CERT/key.pem, $CERT/cert.pem
smtp_tls_security_level = may
disable_vrfy_command = yes
relayhost = [$AT]:2525
smtpd_sasl_local_domain =
maillog_file = /var/log/postfix.log
C
sed "s/  y  -/  $CHROOT  -/; s/^\(127.0.0.1:10027 inet n - \)y/\1$CHROOT/; s/  y  60/  $CHROOT  60/; s/  y  1000/  $CHROOT  1000/" > /etc/postfix/master.cf <<'C'
smtp       inet  n  -  y  -  -  smtpd
submissions inet n  -  y  -  -  smtpd
  -o smtpd_tls_wrappermode=yes -o smtpd_sasl_auth_enable=yes -o smtpd_sasl_type=dovecot -o smtpd_sasl_path=private/ik-auth
  -o smtpd_relay_restrictions=permit_sasl_authenticated,reject -o smtpd_sender_login_maps=socketmap:unix:ik/tables:boxes
pickup     unix  n  -  y  60 1  pickup
cleanup    unix  n  -  y  -  0  cleanup
qmgr       unix  n  -  n  300 1 qmgr
tlsmgr     unix  -  -  y  1000? 1 tlsmgr
rewrite    unix  -  -  y  -  -  trivial-rewrite
bounce     unix  -  -  y  -  0  bounce
defer      unix  -  -  y  -  0  bounce
trace      unix  -  -  y  -  0  bounce
verify     unix  -  -  y  -  1  verify
flush      unix  n  -  y  1000? 0 flush
showq      unix  n  -  y  -  -  showq
proxymap   unix  -  -  n  -  -  proxymap
smtp       unix  -  -  y  -  -  smtp
forward    unix  -  -  y  -  -  smtp
error      unix  -  -  y  -  -  error
retry      unix  -  -  y  -  -  error
lmtp       unix  -  -  y  -  -  lmtp
anvil      unix  -  -  y  -  1  anvil
scache     unix  -  -  y  -  1  scache
postlog    unix-dgram n - n  -  1  postlogd
127.0.0.1:10027 inet n - y - - smtpd
  -o cleanup_service_name=forwarded -o smtpd_recipient_restrictions=permit_mynetworks,reject -o syslog_name=postfix/forwarded
forwarded  unix  n  -  y  -  0  cleanup
  -o syslog_name=postfix/forwarded -o sender_canonical_maps=socketmap:unix:ik/tables:senders -o sender_canonical_classes=envelope_sender -o virtual_alias_maps=
C
mkdir -p /etc/dovecot/ik /var/lib/ikmail; chmod 711 /var/lib/ikmail
mkdir -p /var/lib/ikmail/alice /var/lib/ikmail/bob; chown 100000:100000 /var/lib/ikmail/alice; chown 100001:100001 /var/lib/ikmail/bob; chmod 700 /var/lib/ikmail/*
P=$(openssl passwd -6 trial-password-1); Q=$(openssl passwd -6 trial-password-2)
printf 'anna@a.test:{CRYPT}%s\nfull@a.test:{CRYPT}%s\nbert@b.test:{CRYPT}%s\n' "$P" "$P" "$P" > /etc/dovecot/ik/pass.1; printf 'anna@a.test:{CRYPT}%s\n' "$Q" > /etc/dovecot/ik/pass.2
cat > /etc/dovecot/ik/users <<'U'
anna@a.test::100000:100000::/var/lib/ikmail/alice/a.test/anna::userdb_quota_rule=*:storage=100M
full@a.test::100000:100000::/var/lib/ikmail/alice/a.test/full::userdb_quota_rule=*:storage=20K
bert@b.test::100001:100001::/var/lib/ikmail/bob/b.test/bert::userdb_quota_rule=*:storage=100M
U
chown root:dovecot /etc/dovecot/ik/*; chmod 640 /etc/dovecot/ik/*
sed "s,HERE,$CERT," > /etc/dovecot/dovecot.conf <<'C'
protocols = imap pop3 lmtp
listen = *
base_dir = /run/dovecot
log_path = /var/log/dovecot.log
ssl = required
ssl_cert = <HERE/cert.pem
ssl_key = <HERE/key.pem
ssl_min_protocol = TLSv1.2
auth_mechanisms = plain login
auth_username_format = %Lu
first_valid_uid = 100000
last_valid_uid = 199999
mail_location = maildir:~/Maildir
mail_plugins = quota
passdb {
  driver = passwd-file
  args = /etc/dovecot/ik/pass.1
}
passdb {
  driver = passwd-file
  args = /etc/dovecot/ik/pass.2
}
userdb {
  driver = passwd-file
  args = /etc/dovecot/ik/users
}
namespace inbox {
  inbox = yes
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
  }
  mailbox Trash { 
    special_use = \Trash
    auto = subscribe
  }
}
service lmtp {
  unix_listener /var/spool/postfix/private/ik-lmtp {
    user = postfix
    group = postfix
    mode = 0600
  }
}
service auth {
  unix_listener /var/spool/postfix/private/ik-auth {
    user = postfix
    group = postfix
    mode = 0600
  }
}
service quota-status {
  executable = quota-status -p postfix
  unix_listener /var/spool/postfix/private/ik-quota {
    user = postfix
    mode = 0600
  }
  client_limit = 1
}
service imap-login {
  service_count = 0
  client_limit = 1000
  process_min_avail = 2
  inet_listener imap { 
    port = 0 
  }
}
service pop3-login {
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
  mail_max_userip_connections = 200
  mail_plugins = $mail_plugins imap_quota
}
plugin {
  quota = count:User quota
  quota_vsizes = yes
  quota_status_success = DUNNO
  quota_status_nouser = DUNNO
  quota_status_overquota = "552 5.2.2 This mailbox is full"
}
C

