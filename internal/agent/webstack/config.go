// SPDX-License-Identifier: AGPL-3.0-only

package webstack

import (
	_ "embed" // for the sign-in page
	"fmt"
	"path"
	"strconv"
	"strings"

	"github.com/yacineoualid/innkeeper/internal/cage"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
)

// header starts every file Innkeeper writes for Apache.
const header = "# Written by innkeeper-agent (ADR-0021); changes here are overwritten.\n"

// ondrejSources is the deb822 entry for Ondřej Surý's PHP packages, signed
// with the pinned key only.
func ondrejSources(codename string) string {
	return header + `Types: deb
URIs: https://ppa.launchpadcontent.net/ondrej/php/ubuntu
Suites: ` + codename + `
Components: main
Signed-By: /etc/apt/keyrings/innkeeper-ondrej-php.asc
`
}

// remiRepo is Remi's "safe" repository, whose PHP versions install side by
// side under /opt/remi, signed with the pinned key only.
const remiRepo = header + `[innkeeper-remi-safe]
name=Remi's PHP packages for Enterprise Linux 9, side by side (for Innkeeper)
baseurl=https://rpms.remirepo.net/enterprise/9/safe/$basearch/
enabled=1
gpgcheck=1
gpgkey=file:///etc/pki/rpm-gpg/RPM-GPG-KEY-innkeeper-remi-el9
`

// portsConf is Debian's ports.conf: Apache on loopback only, behind the
// edge, which holds ports 80 and 443.
var portsConf = header + "Listen " + ApacheAddr + "\n"

// apacheModules are the only modules Apache loads (ADR-0021). Modules
// that a .htaccess file could use to run programs as Apache's user, who
// reads every site, or to read the server's state stay off: cgi, cgid,
// include, lua, status, info, userdir and the like.
var apacheModules = []string{
	"access_compat", "alias", "auth_basic", "authn_core", "authn_file", "authz_core", "authz_groupfile",
	"authz_host", "authz_user", "autoindex", "deflate", "dir", "env", "expires", "filter", "headers",
	"mime", "mpm_event", "negotiation", "proxy", "proxy_fcgi", "remoteip", "reqtimeout", "rewrite",
	"setenvif",
}

// rhelModules adds the modules that Debian builds into Apache.
func rhelModules() []string {
	return append([]string{"log_config", "logio", "systemd", "unixd", "version"}, apacheModules...)
}

// rhelModulesConf loads rhelModules, in place of conf.modules.d.
func rhelModulesConf() string {
	var b strings.Builder
	b.WriteString(header)
	b.WriteString("# Only these modules load: httpd.conf includes this file instead of conf.modules.d.\n")
	for _, m := range rhelModules() {
		fmt.Fprintf(&b, "LoadModule %s_module modules/mod_%s.so\n", m, m)
	}
	return b.String()
}

// innkeeperConf is Innkeeper's Apache configuration: a few safe defaults,
// the edge as the only proxy it trusts, a default virtual host that
// refuses every host that is not a site's, then the sites.
func innkeeperConf(sitesDir string) string {
	return header + `
ServerName ` + ApacheHost + `
ServerTokens Prod

# The sites' access logs give the visitor's address, which the edge passes
# on (%a, through remoteip).
LogFormat "%a %l %u %t \"%r\" %>s %O \"%{Referer}i\" \"%{User-Agent}i\"" innkeeper
ServerSignature Off
TraceEnable Off

# For all projects together: the edge lets each have only its places here
# (ADR-0035). Debian's own number is 150.
<IfModule mpm_event_module>
    MaxRequestWorkers 400
</IfModule>

# Only the edge connects (an nftables rule refuses everyone else); it gives
# the visitor's address.
RemoteIPHeader X-Forwarded-For
RemoteIPInternalProxy 127.0.0.1

<Directory />
    Options None
    AllowOverride None
    Require all denied
</Directory>

# The first virtual host on the address answers every host that is not a
# site's: with 403.
<VirtualHost ` + ApacheAddr + `>
    ServerName default.innkeeper.invalid
    DocumentRoot /var/www
    <Location />
        Require all denied
    </Location>
</VirtualHost>

IncludeOptional ` + sitesDir + `/*.conf
`
}

// viewUnit mounts the view of /home that Apache sees (ADR-0017): read-only
// and following no symbolic links, so no link an account plants leads
// Apache out of its site.
const viewUnit = `# Written by innkeeper-agent (ADR-0017, ADR-0021).
[Unit]
Description=Innkeeper: /home, read-only and without symbolic links, for Apache
RequiresMountsFor=/home

[Mount]
What=/home
Where=` + ViewPath + `
Type=none
Options=bind,ro,nosymfollow

[Install]
WantedBy=multi-user.target
`

// apacheDropIn gives Apache the view as /home, so paths are the same for
// Apache and for the accounts' PHP-FPM.
//
// Each of its processes has two log files open for every site. With the usual
// limit of 1024 files, it ends at a reload once there are some 500 sites. On
// Ubuntu, its start script sets a limit of its own, from a variable. And whatever
// ends it, it starts again: all sites with PHP are behind it.
const apacheDropIn = `# Written by innkeeper-agent (ADR-0017, ADR-0021).
[Unit]
Requires=` + ViewUnit + ` ` + FirewallUnit + `
After=` + ViewUnit + ` ` + FirewallUnit + `
StartLimitIntervalSec=0

[Service]
BindReadOnlyPaths=` + ViewPath + `:/home
LimitNOFILE=` + apacheFiles + `
Environment="APACHE_ULIMIT_MAX_FILES=ulimit -n ` + apacheFiles + `"
Restart=on-failure
RestartSec=2
`

// apacheFiles is how many files each of Apache's processes may have open.
const apacheFiles = "65536"

// firewallRules lets only the edge (and root) connect to Apache's port: an
// account's process cannot go around the edge or claim to be a visitor.
func firewallRules(edgeUID uint32) string {
	return fmt.Sprintf(`#!/usr/sbin/nft -f
# Written by innkeeper-agent (ADR-0021): only the edge may connect to Apache.
table inet %[1]s
delete table inet %[1]s
table inet %[1]s {
	chain output {
		type filter hook output priority filter; policy accept;
		tcp dport %[2]d ip daddr 127.0.0.0/8 meta skuid != { 0, %[3]d } reject with tcp reset
	}
}
`, nftTable, ApachePort, edgeUID)
}

// firewallUnit loads the rule at boot, before Apache starts.
func firewallUnit(apacheService string) string {
	return `# Written by innkeeper-agent (ADR-0021).
[Unit]
Description=Innkeeper: only the edge may connect to Apache
After=nftables.service firewalld.service
Before=` + apacheService + `

[Service]
Type=oneshot
RemainAfterExit=yes
ExecStart=/usr/sbin/nft -f ` + firewallFile + `
ExecStop=/usr/sbin/nft delete table inet ` + nftTable + `

[Install]
WantedBy=multi-user.target
`
}

// htaccessDirectives are what .htaccess files may use besides the
// AuthConfig, Indexes, Limit and Options classes: the FileInfo directives
// of the loaded modules, but for ProxyFCGISetEnvIf and
// ProxyFCGIBackendType. With those, one account's .htaccess could send
// another account's pool a script and PHP settings of its own: shown in a
// test on Apache 2.4.58, where neither <Proxy> rules nor <If> sections in
// the virtual host stopped it, as a .htaccess <If> can always nest deeper.
var htaccessDirectives = []string{
	"AcceptPathInfo", "AddCharset", "AddDefaultCharset", "AddEncoding", "AddHandler", "AddInputFilter",
	"AddLanguage", "AddOutputFilter", "AddOutputFilterByType", "AddType", "BrowserMatch", "BrowserMatchNoCase",
	"CGIVar", "DefaultLanguage", "ErrorDocument", "FileETag", "ForceLanguagePriority", "ForceType", "Header",
	"LanguagePriority", "ModMimeUsePathInfo", "MultiviewsMatch", "PassEnv", "Redirect", "RedirectMatch",
	"RedirectPermanent", "RedirectTemp", "RemoveCharset", "RemoveEncoding", "RemoveHandler", "RemoveInputFilter",
	"RemoveLanguage", "RemoveOutputFilter", "RemoveType", "RequestHeader", "RewriteBase", "RewriteCond",
	"RewriteEngine", "RewriteOptions", "RewriteRule", "SetEnv", "SetEnvIf", "SetEnvIfExpr", "SetEnvIfNoCase",
	"SetHandler", "SetInputFilter", "SetOutputFilter", "UnsetEnv",
}

// htaccessOptions are the values that Options may have in a .htaccess file:
// all of them. Without a list, Apache refuses MultiViews and
// SymLinksIfOwnerMatch with an error 500 for the whole site, and Laravel's
// own .htaccess has the first. What they could do is closed elsewhere:
// links by the nosymfollow view, programs and includes by leaving their
// modules out.
const htaccessOptions = "ExecCGI,FollowSymLinks,Includes,IncludesNOEXEC,Indexes,MultiViews,SymLinksIfOwnerMatch"

// vhostConfs are a PHP site's virtual hosts, by the names of their files. Names
// for all below a domain have one each: Apache takes the first host that fits, in
// the order of the files, and must not give a name of its own that somebody has
// to whoever has all names around it. The names begin with "~", which sorts after
// all letters, and those with more dots come first.
func vhostConfs(st Site, logDir string) map[string]string {
	file := st.Account + "-" + st.Name
	out, own := map[string]string{}, st
	own.Hosts = nil
	for _, h := range st.Hosts {
		domain, below := site.AllBelow(h)
		if !below {
			own.Hosts = append(own.Hosts, h)
			continue
		}
		w := st
		w.Hosts = []string{"all." + domain + ".innkeeper.invalid", h}
		out[fmt.Sprintf("~%03d-%s-%s.conf", 999-strings.Count(domain, "."), file, domain)] = vhostConf(w, logDir)
	}
	out[file+".conf"] = vhostConf(own, logDir)
	return out
}

// vhostConf is a PHP site's virtual host. Whatever its .htaccess files
// do, PHP gets a script inside the site's own document root, and the
// panel's settings: the <Location> section comes after them. A request
// that a .htaccess sends to another account's pool therefore names a file
// that pool cannot see, as each pool sees only its own home.
func vhostConf(st Site, logDir string) string {
	name := st.Account + "-" + st.Name + ".site.innkeeper.invalid"
	aliases := ""
	if len(st.Hosts) > 0 {
		name = st.Hosts[0]
		if len(st.Hosts) > 1 {
			aliases = "    ServerAlias " + strings.Join(st.Hosts[1:], " ") + "\n"
		}
	}
	p := poolName(st.Account, st.PHP)
	display := "Off"
	if st.Settings.DisplayErrors {
		display = "On"
	}
	phpValue := fmt.Sprintf(`memory_limit=%dM\nupload_max_filesize=%dM\npost_max_size=%dM\nmax_execution_time=%d\ndisplay_errors=%s`,
		st.Settings.MemoryLimitMiB, st.Settings.UploadMaxMiB, st.Settings.UploadMaxMiB, st.Settings.MaxExecutionSeconds, display)
	return header + "# " + st.Account + "'s site " + st.Name + ", PHP " + st.PHP + `
<VirtualHost ` + ApacheAddr + `>
    # With the scheme that visitors use: Apache's own redirects keep to it.
    ServerName https://` + name + `:443
` + aliases + `    DocumentRoot ` + st.Root + `
    ErrorLog ` + logDir + "/" + st.Account + "-" + st.Name + `/error.log
    CustomLog ` + logDir + "/" + st.Account + "-" + st.Name + `/access.log innkeeper
    <Directory ` + st.Root + `>
        Options SymLinksIfOwnerMatch
        AllowOverride AuthConfig Indexes Limit Options=` + htaccessOptions + ` Nonfatal=All
        AllowOverrideList ` + strings.Join(htaccessDirectives, " ") + `
        Require all granted
        DirectoryIndex index.php index.html
    </Directory>
    <FilesMatch "\.(` + phpEndings + `)$">
        SetHandler "proxy:unix:` + SocketPath(st.Account, st.PHP) + `|fcgi://php-` + p + `/"
    </FilesMatch>
    # Other names of PHP files do not run, and their source is nobody's business.
    <FilesMatch "(?i)\.(?!(?-i:` + phpEndings + `)$)(php[0-9]*|phtml|pht|phps|phar)$">
        Require all denied
    </FilesMatch>
    <Location "/">
        ProxyFCGISetEnvIf "true" !PHP_ADMIN_VALUE
        ProxyFCGISetEnvIf "true" SCRIPT_FILENAME "%{DOCUMENT_ROOT}%{reqenv:SCRIPT_NAME}"
        ProxyFCGISetEnvIf "true" PHP_VALUE "` + phpValue + `"
        ProxyFCGISetEnvIf "true" HTTPS "on"
        ProxyFCGISetEnvIf "true" REQUEST_SCHEME "https"
        ProxyFCGISetEnvIf "true" SERVER_PORT "443"
    </Location>
    # Signing in to WordPress from the panel (ADR-0027, decision 7). The page
    # is root's and outside the site, so no .htaccess file applies to it.
    AliasMatch "^/\.innkeeper/login$" "` + LoginPage + `"
    <Directory "` + path.Dir(LoginPage) + `">
        Options None
        AllowOverride None
        Require all granted
    </Directory>
    <LocationMatch "^/\.innkeeper/login$">
        ProxyFCGISetEnvIf "true" SCRIPT_FILENAME "` + LoginPage + `"
    </LocationMatch>
    # While the agent puts a copy of WordPress back (decision 8). Its database
    # is empty for a moment then, and its own installer would answer.
    RewriteEngine On
    RewriteCond "` + ClosedFile(st.Account, st.Name) + `" -f
    RewriteRule "^" "-" [R=503,L]
    ErrorDocument 503 "` + closedPage + `"
` + errorPages(st) + `    # What Laravel publishes (decision 9). It serves these files through a link
    # in public, which Apache does not follow (ADR-0017). As with the link,
    # only files that are there: the app answers for the rest.
    RewriteCond "` + st.Root + `/storage/$1" !-f
    RewriteCond "` + publishedStorage(st) + `/$1" -f
    RewriteRule "^/storage/(.+)$" "` + publishedStorage(st) + `/$1" [L]
    <Directory "` + publishedStorage(st) + `">
        Options None
        AllowOverride None
        Require all granted
        Header set X-Content-Type-Options "nosniff"
        # People upload these files: none of them is a program, or a setting.
        <FilesMatch "(?i)^\.|\.(php[0-9]*|phtml|pht|phar|phps)(\.|$)">
            Require all denied
        </FilesMatch>
    </Directory>
</VirtualHost>
`
}

// phpEndings are the names of files that run as PHP, besides .php those that
// cPanel's servers and the distributions run, too. Without that, a moved site's
// old.phtml would be sent to visitors as text (ADR-0060, decision 9).
const phpEndings = "php|phtml|php5|php7|php8"

// publishedStorage is where a Laravel app beside a site's document root keeps
// the files that it publishes at /storage.
func publishedStorage(st Site) string { return path.Dir(st.Root) + "/storage/app/public" }

// LoginPage signs people in to their site's WordPress from the panel.
const LoginPage = "/usr/share/innkeeper/wordpress/login.php"

//go:embed login.php
var loginPage []byte

// errorPages are the site's own pages for Apache's errors. A .htaccess file of the site
// comes before them. siterules lets nothing into their names that Apache would read.
func errorPages(st Site) string {
	out := ""
	if st.NotFoundPage != "" {
		out += `    ErrorDocument 404 "` + st.NotFoundPage + "\"\n"
	}
	if st.ForbiddenPage != "" {
		out += `    ErrorDocument 403 "` + st.ForbiddenPage + "\"\n"
	}
	return out
}

// PageCacheHook is what a site's must-use plugin loads (PageCachePlugin). It has
// the edge forget the kept pages when WordPress changes something.
const PageCacheHook = "/usr/share/innkeeper/wordpress/page-cache.php"

//go:embed page-cache.php
var pageCacheHook []byte

// WordPressFolder has the programs in PHP that look after WordPress. They are
// outside every site, and as new as the agent.
const WordPressFolder = "/usr/share/innkeeper/wordpress"

// What a copy of a WordPress site needs (ADR-0087): what holds it back, the
// plugin that loads that, and what gives it its settings and its address.
var (
	//go:embed copy.php
	copyHook []byte
	//go:embed copy-settings.php
	copySettings []byte
	//go:embed address.php
	changeAddress []byte
	//go:embed payments.php
	copyPayments []byte
	//go:embed copy-after.php
	copyAfter []byte
	//go:embed pages.php
	pagesThatMatter []byte
	//go:embed copy-changes.php
	copyChanges []byte
	// CopyPlugin is the must-use plugin that the agent keeps in a copy.
	//go:embed copy-plugin.php
	CopyPlugin string
)

// wordPressFiles are the files in WordPressFolder, by their names.
func wordPressFiles() map[string][]byte {
	return map[string][]byte{
		"page-cache.php": pageCacheHook, "copy.php": copyHook, "copy-settings.php": copySettings, "address.php": changeAddress, "copy-plugin.php": []byte(CopyPlugin),
		"payments.php": copyPayments, "copy-changes.php": copyChanges, "copy-after.php": copyAfter, "pages.php": pagesThatMatter,
	}
}

// PageCachePlugin is the plugin that the agent puts into a WordPress whose pages
// are kept (ADR-0032, decision 8). What it does is outside the site, where it
// is as new as the agent. In a copy of the site elsewhere it does nothing.
const PageCachePlugin = `<?php
/**
 * Plugin Name: Innkeeper page cache
 * Description: Has the server's page cache forget this site's pages when something changes. Innkeeper put it here when the cache was turned on, and takes it away when it is turned off.
 * Author: Innkeeper
 *
 * SPDX-License-Identifier: AGPL-3.0-only
 */
if (is_readable('` + PageCacheHook + `')) {
    require '` + PageCacheHook + `';
}
`

// ClosedFile closes a site at the web server while it exists: every request
// is answered with a page that says so. Only root can make it.
func ClosedFile(account, siteName string) string {
	return closedDir + "/" + account + "-" + siteName
}

const (
	closedDir = "/etc/innkeeper/closed-sites"
	// closedPage is also for a PHP-FPM that does not answer.
	closedPage = "<!doctype html><title>Back in a moment</title><h1>Back in a moment</h1><p>This site cannot be shown now. Try again soon.</p>"
)

// toolsVhostConf is the database tools' virtual host (ADR-0023, decision
// 7): phpMyAdmin and Adminer under their own host name, never the panel's.
// What they only include is never served: phpMyAdmin's code, Adminer
// itself, Innkeeper's includes and settings.
func toolsVhostConf(t Tools, logDir string) string {
	return header + "# The database tools (ADR-0023)" + `
<VirtualHost ` + ApacheAddr + `>
    ServerName https://` + t.Host + `:443
    DocumentRoot ` + toolsDir + `/root
    ErrorLog ` + logDir + "/" + ToolsName + `/error.log
    CustomLog ` + logDir + "/" + ToolsName + `/access.log innkeeper
    Alias /phpmyadmin ` + toolsDir + `/phpmyadmin
    Alias /adminer ` + toolsDir + `/adminer
    <Directory ` + toolsDir + `>
        Options None
        AllowOverride None
        Require all granted
        DirectoryIndex index.php index.html
    </Directory>
    <DirectoryMatch "^` + toolsDir + `/phpmyadmin/(libraries|templates|vendor|sql|examples|doc|locale)/">
        Require all denied
    </DirectoryMatch>
    <FilesMatch "^(adminer|innkeeper|config\.inc|ticket)\.php$|^(composer\.(json|lock)|package\.json|yarn\.lock|ChangeLog|README|RELEASE-DATE-.*|\.innkeeper-release)$">
        Require all denied
    </FilesMatch>
    <FilesMatch "\.php$">
        SetHandler "proxy:unix:` + toolsSocket + `|fcgi://` + ToolsName + `/"
    </FilesMatch>
    <Location "/">
        ProxyFCGISetEnvIf "true" HTTPS "on"
        ProxyFCGISetEnvIf "true" REQUEST_SCHEME "https"
        ProxyFCGISetEnvIf "true" SERVER_PORT "443"
    </Location>
    Header always set Referrer-Policy "no-referrer"
    Header always set X-Content-Type-Options "nosniff"
</VirtualHost>
`
}

// toolsPoolConf is the tools' PHP-FPM master: their own user, no program
// run from PHP, and files only in their own directories.
func toolsPoolConf() string {
	return `; Written by innkeeper-agent (ADR-0023): the database tools.
[global]
error_log = syslog
syslog.ident = ` + unitPrefix + ToolsName + `
daemonize = no

[` + ToolsName + `]
listen = ` + toolsSocket + `
` + poolProcesses(4) + `clear_env = yes
security.limit_extensions = .php
php_admin_value[session.save_path] = ` + toolsDataDir + `/sessions
php_admin_value[upload_tmp_dir] = ` + toolsDataDir + `/tmp
php_admin_value[sys_temp_dir] = ` + toolsDataDir + `/tmp
php_admin_value[open_basedir] = ` + toolsDir + `/:` + toolsDataDir + `/:` + toolsRunDir + `/
php_admin_value[disable_functions] = exec,passthru,shell_exec,system,proc_open,popen,pcntl_exec
php_admin_value[memory_limit] = 256M
php_admin_value[upload_max_filesize] = 64M
php_admin_value[post_max_size] = 64M
php_admin_value[max_execution_time] = 300
php_admin_flag[expose_php] = off
`
}

// poolConf is the configuration of an account's PHP-FPM master for a
// version. It runs as the account; systemd hands it its socket, which
// FPM_SOCKETS names (serviceUnit).
func poolConf(p pool) string {
	if p.tools {
		return toolsPoolConf()
	}
	if p.webmail {
		return webmailPoolConf(p)
	}
	name := poolName(p.account, p.version)
	return fmt.Sprintf(`; Written by innkeeper-agent (ADR-0021): %[1]s's PHP %[2]s.
[global]
error_log = syslog
syslog.ident = %[3]s%[4]s
daemonize = no

[%[1]s]
listen = %[5]s
%[6]sclear_env = yes
security.limit_extensions = .php .phtml .php5 .php7 .php8
php_admin_value[session.save_path] = /home/%[1]s/.php/sessions
php_admin_value[sendmail_path] = "%[7]s -t -i"
php_admin_flag[expose_php] = off
`, p.account, p.version, unitPrefix, name, SocketPath(p.account, p.version), poolProcesses(p.maxChildren), cage.Sendmail)
}

// poolProcesses are a pool's settings for its workers: at most so many at once,
// and always one that waits for a visitor.
//
// With pm = ondemand, the last worker ends after a while without visitors. That
// has a fault: if somebody comes in just that moment, PHP-FPM counts on the
// worker that is about to end, and nobody answers until the next visitor comes.
// On a site with a visitor every ten seconds, one page in some hundreds hung.
func poolProcesses(most int) string {
	return fmt.Sprintf(`pm = dynamic
pm.max_children = %d
pm.start_servers = 1
pm.min_spare_servers = 1
pm.max_spare_servers = %d
pm.max_requests = 500
`, most, min(2, most))
}

// socketUnit is the pool's socket: open whether or not the master runs,
// so the first request starts it; Apache's group may connect.
func socketUnit(p pool, apacheGroup string) string {
	what := p.account
	if p.tools {
		what = "the database tools"
	}
	if p.webmail {
		what = "the webmail of " + p.account
	}
	return `# Written by innkeeper-agent (ADR-0021).
[Unit]
Description=Innkeeper: PHP ` + p.version + ` for ` + what + `

[Socket]
ListenStream=` + p.socket() + `
SocketUser=root
SocketGroup=` + apacheGroup + `
SocketMode=0660
DirectoryMode=0755

[Install]
WantedBy=sockets.target
`
}

// serviceUnit runs the account's PHP-FPM master in its slice and sandbox
// (ADR-0005): its own home only, a private /tmp, no other process, no
// FIFOs (ADR-0017), and on AlmaLinux in unconfined_service_t.
//
// The account's containers run as the same user. Without a user namespace of
// its own, PHP would see their processes in /proc, and through them read and
// write their files and Podman's storage, which no code of the project's may
// (ADR-0026, decision 4). /run/innkeeper, where Podman keeps what runs, is
// covered as a whole: what is made there later is out of sight too.
//
// Its /tmp is a folder of the project's on the disk with the homes, where it
// counts for the project (ADR-0031). systemd's private one is on the server's
// own disk, which PHP could then fill past any limit. It is emptied when the
// pool stops.
//
// Not RestrictSUIDSGID=. A site's folders have the setgid bit, which gives
// new files the web servers' group (ADR-0017), and WordPress makes a folder
// with the mode of the one above it: with the option it cannot make its
// uploads folder. The option would protect nothing. The kernel takes the bit
// off a program whose group is not the account's, and a setuid program of the
// account's runs as the account.
func serviceUnit(p pool, fam family, selinux bool) string {
	if p.tools {
		return toolsServiceUnit(p, fam, selinux)
	}
	if p.webmail {
		return webmailServiceUnit(p, fam, selinux)
	}
	name := poolName(p.account, p.version)
	uid := strconv.FormatUint(uint64(p.uid), 10)
	ctx := ""
	if selinux {
		ctx = "SELinuxContext=system_u:system_r:unconfined_service_t:s0\n"
	}
	temp := p.temp()
	return `# Written by innkeeper-agent (ADR-0005, ADR-0021).
[Unit]
Description=Innkeeper: PHP ` + p.version + ` for ` + p.account + `
Requires=` + unitPrefix + name + `.socket
After=` + unitPrefix + name + `.socket

[Service]
Type=notify
User=` + p.account + `
Group=` + p.account + `
Slice=user-` + uid + `.slice
Environment=FPM_SOCKETS=` + SocketPath(p.account, p.version) + `=3
ExecStart=` + fpmBinary(fam, p.version) + ` --nodaemonize --fpm-config ` + poolConfDir + `/` + name + `.conf
ExecReload=/bin/kill -USR2 $MAINPID
ExecStopPost=/usr/bin/find /tmp -xdev -mindepth 1 -delete
KillMode=mixed
UMask=0022
ProtectSystem=strict
ProtectHome=tmpfs
BindPaths=/home/` + p.account + p.atOldHome() + ` ` + temp + `:/tmp ` + temp + `:/var/tmp
TemporaryFileSystem=/run/innkeeper:ro` + p.aroundOldHome() + `
BindReadOnlyPaths=` + poolSockDir + `
PrivateUsers=yes
ProtectProc=invisible
NoNewPrivileges=yes
CapabilityBoundingSet=
RestrictRealtime=yes
LockPersonality=yes
ProtectKernelTunables=yes
ProtectKernelModules=yes
ProtectKernelLogs=yes
ProtectControlGroups=yes
ProtectClock=yes
ProtectHostname=yes
SystemCallArchitectures=native
SystemCallFilter=~mknod mknodat
SystemCallErrorNumber=EPERM
` + ctx
}

// atOldHome shows the home at the place that it had on another server, too.
func (p pool) atOldHome() string {
	if p.oldHome == "" {
		return ""
	}
	return " /home/" + p.account + ":" + p.oldHome
}

// aroundOldHome covers the folder that the old place is in, such as /home2, with an empty one. systemd
// makes a place to mount at where there is none: without this on the server's own disk, where it
// stays, and where the PHP of every customer reads the names of those who came from elsewhere.
// /home is covered already.
func (p pool) aroundOldHome() string {
	dir := path.Dir(p.oldHome)
	if p.oldHome == "" || dir == "/home" {
		return ""
	}
	return " " + dir + ":ro"
}

// toolsServiceUnit runs the tools' PHP-FPM master as their own user, who
// reads no home and writes only the tools' own directories.
func toolsServiceUnit(p pool, fam family, selinux bool) string {
	ctx := ""
	if selinux {
		ctx = "SELinuxContext=system_u:system_r:unconfined_service_t:s0\n"
	}
	return `# Written by innkeeper-agent (ADR-0023): the database tools.
[Unit]
Description=Innkeeper: PHP ` + p.version + ` for the database tools
Requires=` + unitPrefix + ToolsName + `.socket
After=` + unitPrefix + ToolsName + `.socket

[Service]
Type=notify
User=` + ToolsName + `
Group=` + ToolsName + `
Environment=FPM_SOCKETS=` + toolsSocket + `=3
ExecStart=` + fpmBinary(fam, p.version) + ` --nodaemonize --fpm-config ` + poolConfDir + `/` + ToolsName + `.conf
ExecReload=/bin/kill -USR2 $MAINPID
KillMode=mixed
UMask=0077
MemoryMax=512M
TasksMax=64
ProtectSystem=strict
ProtectHome=yes
ReadWritePaths=` + toolsDataDir + ` ` + toolsRunDir + `
PrivateTmp=yes
ProtectProc=invisible
NoNewPrivileges=yes
CapabilityBoundingSet=
RestrictSUIDSGID=yes
RestrictRealtime=yes
LockPersonality=yes
ProtectKernelTunables=yes
ProtectKernelModules=yes
ProtectKernelLogs=yes
ProtectControlGroups=yes
ProtectClock=yes
ProtectHostname=yes
SystemCallArchitectures=native
SystemCallFilter=~mknod mknodat
SystemCallErrorNumber=EPERM
` + ctx
}

// logrotateConf rotates the sites' logs daily and keeps 14 days of them
// (ADR-0021); Apache reopens them after a graceful reload.
func logrotateConf(lay layout) string {
	return header + lay.logDir + `/*/*.log {
    daily
    rotate 14
    missingok
    notifempty
    compress
    delaycompress
    sharedscripts
    postrotate
        systemctl reload ` + lay.service + ` >/dev/null 2>&1 || true
    endscript
}
`
}
