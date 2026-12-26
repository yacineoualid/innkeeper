// SPDX-License-Identifier: AGPL-3.0-only

package webstack

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/yacineoualid/innkeeper/internal/hosting/post"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
)

// Webmail is the webmail of a project's domains (ADR-0039): Roundcube's one copy of files,
// run for each project by a PHP-FPM master of its own, whose user has nothing else.
type Webmail struct {
	Account string
	// UID is the project's: its webmail counts for it.
	UID uint32
	// Hosts are its names, such as webmail.example.com, at least one.
	Hosts []string
	PHP   string
}

// WebmailWorkers is how many requests a project's webmail works on at once.
const WebmailWorkers = 6

// Where webmail lives: see package webmail.
const (
	webmailDir     = "/usr/share/innkeeper/webmail"
	webmailDataDir = "/var/lib/innkeeper/webmail"
	webmailConfDir = "/etc/innkeeper/webmail"
	webmailRunDir  = "/run/innkeeper/webmail"
)

// WebmailName names a project's webmail: its virtual host, pool and logs. No account can
// have it, as account names have no hyphen.
func WebmailName(account string) string { return "innkeeper-webmail-" + account }

func (w Webmail) check() error {
	if _, ok := site.FindPHPVersion(w.PHP); !ok {
		return fmt.Errorf("PHP %q is not a version that webmail can use", w.PHP)
	}
	if _, err := post.WebmailUserID(w.UID); err != nil || len(w.Hosts) == 0 {
		return fmt.Errorf("the webmail of %s has no user or no name", w.Account)
	}
	for _, name := range w.Hosts {
		if h, err := site.CleanHost(name); err != nil || h != name {
			return fmt.Errorf("the webmail's host %q is not a host name", name)
		}
	}
	return nil
}

// webmailPolicy keeps a script that got into a message from much: it can load nothing
// from elsewhere and send nothing there. Roundcube has scripts within its pages.
// Pictures from elsewhere are for whoever asks for them.
const webmailPolicy = "default-src 'self'; script-src 'self' 'unsafe-inline' 'unsafe-eval'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob: https: http:; " +
	"font-src 'self' data:; connect-src 'self'; object-src 'none'; frame-src 'self' blob:; frame-ancestors 'self'; form-action 'self'; base-uri 'self'"

// webmailVhostConf serves two scripts and what they need of pictures, styles and
// scripts for the browser. Apache sends the latter itself; Roundcube would start PHP for
// each.
func webmailVhostConf(w Webmail, logDir string) string {
	name, code := WebmailName(w.Account), webmailDir+"/roundcube"
	alias := ""
	if len(w.Hosts) > 1 {
		alias = "    ServerAlias " + strings.Join(w.Hosts[1:], " ") + "\n"
	}
	return header + "# The webmail of " + w.Account + ` (ADR-0039)
<VirtualHost ` + ApacheAddr + `>
    ServerName https://` + w.Hosts[0] + `:443
` + alias + `    DocumentRoot ` + code + `/public_html
    ErrorLog ` + logDir + "/" + name + `/error.log
    CustomLog ` + logDir + "/" + name + `/access.log innkeeper
    AliasMatch "^/static\.php/((?:skins|plugins|program)/.+\.(?:css|js|png|svg|gif|jpg|ico|woff2?))$" "` + code + `/$1"
    <Directory ` + code + `>
        Options None
        AllowOverride None
        Require all denied
        DirectoryIndex index.php
    </Directory>
    <DirectoryMatch "^` + code + `/(public_html|skins|plugins|program)(/|$)">
        Require all granted
    </DirectoryMatch>
    <FilesMatch "\.php$">
        Require all denied
    </FilesMatch>
    <Directory ` + code + `/public_html>
        <FilesMatch "^(index|signon|static)\.php$">
            Require all granted
            SetHandler "proxy:unix:` + poolSockDir + "/" + name + `.sock|fcgi://` + name + `/"
        </FilesMatch>
    </Directory>
    <Location "/">
        ProxyFCGISetEnvIf "true" HTTPS "on"
        ProxyFCGISetEnvIf "true" REQUEST_SCHEME "https"
        ProxyFCGISetEnvIf "true" SERVER_PORT "443"
    </Location>
    Header always set Content-Security-Policy "` + webmailPolicy + `"
    Header always set Referrer-Policy "no-referrer"
    Header always set X-Content-Type-Options "nosniff"
    Header always set X-Robots-Tag "noindex"
</VirtualHost>
`
}

// webmailPoolConf is the pool of a project's webmail: no program run from PHP, and files
// only in its own folders.
func webmailPoolConf(p pool) string {
	name, data := WebmailName(p.account), webmailDataDir+"/"+p.account
	return `; Written by innkeeper-agent (ADR-0039): the webmail of ` + p.account + `.
[global]
error_log = syslog
syslog.ident = ` + unitPrefix + name + `
daemonize = no

[` + name + `]
listen = ` + p.socket() + `
pm = ondemand
pm.max_children = ` + strconv.Itoa(p.maxChildren) + `
pm.process_idle_timeout = 10s
pm.max_requests = 500
clear_env = yes
env[INNKEEPER_WEBMAIL] = ` + webmailConfDir + `/` + p.account + `.json
security.limit_extensions = .php
php_admin_value[session.save_path] = ` + data + `/sessions
php_admin_value[session.gc_probability] = 1
php_admin_value[session.gc_divisor] = 100
php_admin_value[session.gc_maxlifetime] = 43200
php_admin_value[session.cookie_httponly] = 1
php_admin_value[session.cookie_samesite] = Lax
php_admin_value[upload_tmp_dir] = ` + data + `/tmp
php_admin_value[sys_temp_dir] = ` + data + `/tmp
php_admin_value[open_basedir] = ` + webmailDir + `/:` + data + `/:` + webmailConfDir + `/:` + webmailRunDir + `/
php_admin_value[disable_functions] = exec,passthru,shell_exec,system,proc_open,popen,pcntl_exec,pcntl_fork,mail,dl
php_admin_value[allow_url_include] = 0
php_admin_value[memory_limit] = 256M
php_admin_value[upload_max_filesize] = 36M
php_admin_value[post_max_size] = 40M
php_admin_value[max_execution_time] = 120
php_admin_flag[expose_php] = off
`
}

// webmailServiceUnit runs a project's webmail as a user of its own that is in no list of
// users, so root starts it and gives its rights up at once. It sees no home, no mail, no
// other project's webmail and nothing of Innkeeper's, and reaches only the server itself:
// what it may reach there, the agent's rules for outgoing connections say.
func webmailServiceUnit(p pool, fam family, selinux bool) string {
	name := WebmailName(p.account)
	id, _ := post.WebmailUserID(p.uid) // checked in Sync
	uid := strconv.FormatUint(uint64(id), 10)
	ctx := ""
	if selinux {
		ctx = "SELinuxContext=system_u:system_r:unconfined_service_t:s0\n"
	}
	conf := poolConfDir + "/" + name + ".conf"
	return `# Written by innkeeper-agent (ADR-0039): the webmail of ` + p.account + `.
[Unit]
Description=Innkeeper: webmail of ` + p.account + `
Requires=` + unitPrefix + name + `.socket
After=` + unitPrefix + name + `.socket

[Service]
Type=notify
NotifyAccess=all
Slice=user-` + strconv.FormatUint(uint64(p.uid), 10) + `.slice
Environment=FPM_SOCKETS=` + p.socket() + `=3
ExecStart=/usr/bin/setpriv --reuid=` + uid + ` --regid=` + uid + ` --clear-groups --inh-caps=-all ` + fpmBinary(fam, p.version) + ` --nodaemonize --fpm-config ` + conf + `
ExecReload=/bin/kill -USR2 $MAINPID
KillMode=mixed
UMask=0077
MemoryMax=512M
TasksMax=48
ProtectSystem=strict
ProtectHome=yes
PrivateTmp=yes
PrivateDevices=yes
TemporaryFileSystem=/var/lib/innkeeper:ro /etc/innkeeper:ro /run:ro
BindPaths=` + webmailDataDir + `/` + p.account + ` ` + webmailRunDir + `/` + p.account + `
BindReadOnlyPaths=` + webmailConfDir + `/` + p.account + `.json ` + conf + ` /run/systemd/notify /run/systemd/journal
IPAddressDeny=any
IPAddressAllow=localhost
RestrictAddressFamilies=AF_UNIX AF_INET
ProtectProc=invisible
NoNewPrivileges=yes
CapabilityBoundingSet=CAP_SETUID CAP_SETGID
RestrictSUIDSGID=yes
RestrictNamespaces=yes
RestrictRealtime=yes
LockPersonality=yes
ProtectKernelTunables=yes
ProtectKernelModules=yes
ProtectKernelLogs=yes
ProtectControlGroups=yes
ProtectClock=yes
ProtectHostname=yes
SystemCallArchitectures=native
SystemCallFilter=~mknod mknodat @debug @mount @module @raw-io @reboot @swap
SystemCallErrorNumber=EPERM
` + ctx
}
