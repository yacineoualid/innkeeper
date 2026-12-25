#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# Measures a WordPress behind Apache, NGINX and NGINX's page cache, straight and
# through Innkeeper's edge (ADR-0032). For a disposable Ubuntu 24.04, as root:
#
#   apt-get install -y apache2 nginx-light php8.3-fpm php8.3-mysql php8.3-xml \
#       php8.3-mbstring mariadb-server wrk
#   run.sh INNKEEPER_EDGE WP_CLI
#
# INNKEEPER_EDGE is the built program, WP_CLI is wp-cli.phar. Everything is in a
# folder of its own under /tmp, on ports of its own, and goes at the end.
# SECONDS_EACH is how long each number is measured.
set -euo pipefail

if [[ $EUID -ne 0 || $# -ne 2 ]]; then
	sed -n '4,14p' "$0" >&2
	exit 2
fi
edge=$(realpath "$1") wpcli=$(realpath "$2") each=${SECONDS_EACH:-6}
cd /
lab=$(mktemp -d /tmp/ik-fast.XXXXXX)
chmod 755 "$lab"
mkdir "$lab"/{db,run,site,static,log,cache,edge}
chmod 1777 "$lab/run"
stop() {
	local f
	for f in edge apache nginx fpm db; do
		if [[ -s $lab/run/$f.pid ]]; then kill "$(<"$lab/run/$f.pid")" 2>/dev/null || true; fi
	done
	sleep 2
	userdel ik-fast 2>/dev/null || true
	hosts=$(grep -v ' # ik-fast$' /etc/hosts) && printf '%s\n' "$hosts" >/etc/hosts
	rm -rf "${lab:?}"
}
trap stop EXIT
install -m 0644 "$wpcli" "$lab/wp-cli.phar" # its folder may be closed to the user below
wpcli=$lab/wp-cli.phar

# One database, one pool of PHP as Innkeeper sets it up, and one WordPress.
useradd -M -s /usr/sbin/nologin ik-fast
chown mysql "$lab/db"
mariadb-install-db --no-defaults --user=mysql --datadir="$lab/db" >/dev/null 2>&1
mariadbd --no-defaults --user=mysql --datadir="$lab/db" --socket="$lab/run/db.sock" --skip-networking --pid-file="$lab/run/db.pid" \
	--innodb-buffer-pool-size=256M >"$lab/log/db.log" 2>&1 &
for _ in {1..100}; do
	if mariadb-admin --no-defaults --socket="$lab/run/db.sock" ping >/dev/null 2>&1; then break; fi
	sleep 0.2
done
mariadb --no-defaults --socket="$lab/run/db.sock" -e "CREATE DATABASE wp; CREATE USER wp@localhost IDENTIFIED BY 'wp'; GRANT ALL ON wp.* TO wp@localhost"
cat >"$lab/fpm.conf" <<E1
[global]
error_log = $lab/log/fpm.log
pid = $lab/run/fpm.pid
[wp]
user = ik-fast
group = ik-fast
listen = $lab/run/php.sock
listen.owner = www-data
listen.group = www-data
pm = ondemand
pm.max_children = 16
pm.process_idle_timeout = 10s
pm.max_requests = 500
E1
php-fpm8.3 --fpm-config "$lab/fpm.conf"
chown ik-fast "$lab/site"
wp() { setpriv --reuid=ik-fast --regid=ik-fast --clear-groups env HOME="$lab/run" php -d memory_limit=512M "$wpcli" --path="$lab/site" --quiet "$@"; }
wp core download
wp config create --dbname=wp --dbuser=wp --dbpass=wp --dbhost="localhost:$lab/run/db.sock"
wp core install --url=https://bench.test --title=Bench --admin_user=a --admin_password=aaaaaaaaaaaa --admin_email=a@example.com --skip-email
wp option update siteurl https://bench.test # else it takes the folder's name for a part of its address
wp option update home https://bench.test
wp option update permalink_structure '/%postname%/'
wp post generate --count=40
cat >"$lab/site/.htaccess" <<'E1'
RewriteEngine On
RewriteBase /
RewriteRule ^index\.php$ - [L]
RewriteCond %{REQUEST_FILENAME} !-f
RewriteCond %{REQUEST_FILENAME} !-d
RewriteRule . /index.php [L]
E1

# Apache as Innkeeper sets it up (ADR-0021).
{
	printf '%s\n' "ServerRoot /etc/apache2" "PidFile $lab/run/apache.pid" "DefaultRuntimeDir $lab/run" "User www-data" "Group www-data" \
		"Listen 127.0.0.1:18081" "ServerName bench.test" "ErrorLog $lab/log/apache.log"
	for m in alias authn_core authz_core authz_host deflate dir env expires filter headers mime mpm_event negotiation proxy proxy_fcgi remoteip reqtimeout rewrite setenvif; do
		echo "LoadModule ${m}_module /usr/lib/apache2/modules/mod_$m.so"
	done
	cat /etc/apache2/mods-available/{mime,mpm_event,deflate,setenvif}.conf
	cat <<E1
LogFormat "%a %l %u %t \"%r\" %>s %O" innkeeper
<Directory />
    AllowOverride None
    Require all denied
</Directory>
<VirtualHost 127.0.0.1:18081>
    DocumentRoot $lab/site
    CustomLog $lab/log/apache-access.log innkeeper
    <Directory $lab/site>
        Options SymLinksIfOwnerMatch
        AllowOverride AuthConfig Indexes Limit FileInfo Options=FollowSymLinks,MultiViews,SymLinksIfOwnerMatch Nonfatal=All
        Require all granted
        DirectoryIndex index.php index.html
    </Directory>
    <FilesMatch "\.php$">
        SetHandler "proxy:unix:$lab/run/php.sock|fcgi://php-wp/"
    </FilesMatch>
    <Location "/">
        ProxyFCGISetEnvIf "true" HTTPS "on"
    </Location>
</VirtualHost>
E1
} >"$lab/apache.conf"
apache2 -f "$lab/apache.conf"

# NGINX, without and with its page cache.
server() {
	cat <<E1
	server {
		listen 127.0.0.1:$1; server_name _; root $lab/site; index index.php index.html; disable_symlinks if_not_owner;
		location / { try_files \$uri \$uri/ /index.php\$is_args\$args; }
		location ~ \\.php\$ {
			try_files \$uri =404; include /etc/nginx/fastcgi_params; fastcgi_pass unix:$lab/run/php.sock;
			fastcgi_param SCRIPT_FILENAME \$document_root\$fastcgi_script_name; fastcgi_param HTTPS on; $2
		}
	}
E1
}
cat >"$lab/nginx.conf" <<E1
user www-data; worker_processes auto; pid $lab/run/nginx.pid; error_log $lab/log/nginx.log;
events { worker_connections 1024; }
http {
	include /etc/nginx/mime.types; sendfile on;
	gzip on; gzip_proxied any; gzip_comp_level 5; gzip_types text/css application/javascript;
	access_log $lab/log/nginx-access.log;
	fastcgi_cache_path $lab/cache levels=1:2 keys_zone=wp:10m use_temp_path=off;
$(server 18082 "")
$(server 18083 "fastcgi_cache wp; fastcgi_cache_key \$request_method\$host\$request_uri; fastcgi_cache_valid 200 10s; fastcgi_cache_use_stale updating; fastcgi_cache_background_update on; fastcgi_cache_lock on;")
}
E1
chown www-data "$lab/cache"
nginx -c "$lab/nginx.conf" 2>/dev/null

# The edge, with its own test certificates.
"$edge" -http-port 18090 -https-port 18443 -control "$lab/run/edge.sock" -state "$lab/edge/routes.json" \
	-settings "$lab/edge/settings.json" -storage "$lab/edge/certs" -issuer internal >"$lab/log/edge.log" 2>&1 &
echo $! >"$lab/run/edge.pid"
# The edge wants a name, and wrk looks it up. Who comes over loopback is no
# visitor for the edge's page cache, so it is this machine's other address.
echo "$(hostname -I | cut -d' ' -f1) bench.test # ik-fast" >>/etc/hosts
sleep 2
route() { curl -sf --noproxy '*' --unix-socket "$lab/run/edge.sock" -X PUT -H 'Content-Type: application/json' -d "[{\"host\":\"bench.test\",$1}]" http://edge/routes; }

css=/wp-includes/css/dist/block-library/style.min.css
mkdir -p "$lab/static/public${css%/*}"
cp "$lab/site$css" "$lab/static/public$css"
chmod -R a+rX "$lab/static"

browser=(-H "Host: bench.test" -H "Accept-Encoding: gzip, deflate, br, zstd")
# measure WHAT URL CONNECTIONS
measure() {
	local r size
	size=$(curl -sk --noproxy '*' "${browser[@]}" -o /dev/null -w '%{http_code}, %{size_download} bytes' "$2")
	r=$(wrk -t2 -c"$3" -d"${each}s" --latency "${browser[@]}" "$2")
	printf '| %s | %s | %s | %s |\n' "$1" "$(awk '/Requests\/sec/ {printf "%.0f", $2}' <<<"$r")" "$(awk '/ 50%/ {print $2}' <<<"$r")" "$size"
}
echo "$(nproc) processors, $(apache2 -v | sed -n 's/^Server version: //p'), $(nginx -v 2>&1 | cut -d/ -f2-), PHP $(php -r 'echo PHP_VERSION;'), WordPress $(setpriv --reuid=ik-fast --regid=ik-fast --clear-groups env HOME="$lab/run" php "$wpcli" --path="$lab/site" core version)"
printf '\n| What | A second | Median | One answer |\n|---|---|---|---|\n'
for x in "Apache:18081" "NGINX:18082" "NGINX, page cache:18083"; do
	measure "${x%:*}: home page" "http://127.0.0.1:${x##*:}/" 16
	route "\"backend\":\"127.0.0.1:${x##*:}\""
	measure "Edge, ${x%:*}: home page" https://bench.test:18443/ 16
	if [[ $x != *cache* ]]; then measure "Edge, ${x%:*}: style sheet" "https://bench.test:18443$css" 64; fi
done
# The edge's own page cache (slice 13), before Apache.
route '"backend":"127.0.0.1:18081","cache":{"seconds":60,"site":"bench","account":1000}'
for url in / "$css"; do
	for _ in 1 2; do curl -sk --noproxy '*' "${browser[@]}" -o /dev/null "https://bench.test:18443$url"; done
done
measure "Edge with its page cache, Apache: home page" https://bench.test:18443/ 64
measure "Edge with its page cache, Apache: style sheet" "https://bench.test:18443$css" 64
curl -sk --noproxy '*' "${browser[@]}" -H 'Accept-Encoding: gzip' -o "$lab/static/public/page.gz" http://127.0.0.1:18081/
chmod a+r "$lab/static/public/page.gz"
route "\"home\":\"$lab/static\",\"root\":\"public\""
measure "Edge alone: style sheet" "https://bench.test:18443$css" 64
measure "Edge alone: the home page's bytes, compressed before" https://bench.test:18443/page.gz 64
