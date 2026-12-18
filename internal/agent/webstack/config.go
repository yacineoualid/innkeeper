// SPDX-License-Identifier: AGPL-3.0-only

package webstack

import (
	"fmt"
	"strings"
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
ServerSignature Off
TraceEnable Off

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
const apacheDropIn = `# Written by innkeeper-agent (ADR-0017, ADR-0021).
[Unit]
Requires=` + ViewUnit + ` ` + FirewallUnit + `
After=` + ViewUnit + ` ` + FirewallUnit + `

[Service]
BindReadOnlyPaths=` + ViewPath + `:/home
`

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
