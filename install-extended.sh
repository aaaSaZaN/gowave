#!/usr/bin/env bash
# Second stage of install.sh --my-next-install-would-be-manual.
if [[ ${BASH_SOURCE[0]:-$0} = "$0" ]]; then
    printf '%s\n' 'Запустите / Run: sudo bash install.sh --my-next-install-would-be-manual' >&2
    exit 2
fi

NODE_PORT=2222
XRAY_PORT=18443
STEAL_TLS_PORT=8443
NODE_FIREWALL_UNIT=/etc/systemd/system/gowave-node.service.d/90-gowave-loopback.conf
SUB_DOMAIN=''
NODE_DOMAIN=''
SUB_PORT=''

extended_open() {
    local old_dir legacy_dir='' subpage_env=$SUBPAGE_DIR/.env legacy_env=$SUBPAGE_DIR/service.env
    have flock || pkg_install util-linux
    install -d -m 0700 /run/gowave-extended
    exec 9>/run/gowave-extended/install.lock
    flock -n 9 || die "$(t 'Расширенная установка уже запущена.' 'An extended installation is already running.')"

    if [ -z "$MODE" ]; then
        [ ! -e "$SUBPAGE_DIR" ] && [ ! -L "$SUBPAGE_DIR" ] ||
            die "$(t "Каталог $SUBPAGE_DIR уже занят." "The directory $SUBPAGE_DIR is already in use.")"
        return
    fi
    [ "$MODE" = native ] && [ "$(env_get "$ENV_FILE" GOWAVE_PROXY)" = nginx-stream ] &&
        [ "$(env_get "$ENV_FILE" APP_HOST)" = 127.0.0.1 ] ||
        die "$(t 'Расширенный режим предназначен для новой установки или её продолжения.' 'Extended mode is for a new installation or resuming one.')"

    DOMAIN=$(env_get "$ENV_FILE" PANEL_DOMAIN)
    PANEL_BASE_PATH=$(env_get "$ENV_FILE" PANEL_BASE_PATH)
    APP_PORT=$(env_get "$ENV_FILE" APP_PORT)
    SUB_DOMAIN=$(env_get "$ENV_FILE" SUB_PUBLIC_DOMAIN)
    NODE_DOMAIN=$(env_get "$ENV_FILE" NODE_DOMAIN)
    SUB_PORT=$(env_get "$ENV_FILE" SUBPAGE_PORT)

    for old_dir in "$INSTALL_DIR/extended" /opt/gowave-extended; do
        if [ ! -L "$old_dir" ] && [ -f "$old_dir/settings" ] &&
            [ "$(stat -c '%u:%a' "$old_dir")" = 0:700 ] &&
            [ "$(env_get "$old_dir/settings" PANEL_DOMAIN)" = "$DOMAIN" ] &&
            [ "$(env_get "$old_dir/settings" SUB_DOMAIN)" = "$SUB_DOMAIN" ]; then
            legacy_dir=$old_dir
            NODE_DOMAIN=${NODE_DOMAIN:-$(env_get "$old_dir/settings" NODE_DOMAIN)}
            SUB_PORT=${SUB_PORT:-$(env_get "$old_dir/settings" SUB_PORT)}
            break
        fi
    done

    valid_domain "$DOMAIN" && valid_domain "$SUB_DOMAIN" && valid_domain "$NODE_DOMAIN" &&
        [[ $DOMAIN != "$SUB_DOMAIN" && $SUB_DOMAIN != "$NODE_DOMAIN" ]] &&
        [[ $DOMAIN != "$NODE_DOMAIN" || $PANEL_BASE_PATH != / ]] &&
        [[ $APP_PORT =~ ^[0-9]{1,5}$ && $SUB_PORT =~ ^[0-9]{1,5}$ ]] &&
        [ "$PANEL_BASE_PATH" = "$(normalize_panel_path "$PANEL_BASE_PATH")" ] ||
        die "$(t 'Не удалось прочитать настройки расширенной установки.' 'Could not load the extended installation settings.')"

    if [ -n "$legacy_dir" ]; then
        env_set "$ENV_FILE" NODE_DOMAIN "$NODE_DOMAIN"
        env_set "$ENV_FILE" SUBPAGE_PORT "$SUB_PORT"
        if [ -d "$legacy_dir/subpage" ] && [ ! -L "$legacy_dir/subpage" ] &&
            [ "$(stat -c '%u:%a' "$legacy_dir/subpage")" = 0:700 ] &&
            [ ! -e "$SUBPAGE_DIR" ] && [ ! -L "$SUBPAGE_DIR" ]; then
            mv -T -- "$legacy_dir/subpage" "$SUBPAGE_DIR"
        fi
        if [ ! -e "$legacy_dir/subpage" ] && [ ! -L "$legacy_dir/subpage" ]; then
            rm -f -- "$legacy_dir/settings" "$legacy_dir/complete" "$legacy_dir/node-install-started" "$legacy_dir/subpage-token"
            rmdir "$legacy_dir" 2>/dev/null || true
        fi
    fi
    if [ -e "$SUBPAGE_DIR" ] || [ -L "$SUBPAGE_DIR" ]; then
        [ ! -L "$SUBPAGE_DIR" ] && [ "$(stat -c '%u:%a' "$SUBPAGE_DIR")" = 0:700 ] ||
            die "$(t "Для $SUBPAGE_DIR нужны владелец root и права 0700." "$SUBPAGE_DIR must be owned by root with mode 0700.")"
        if [ ! -f "$subpage_env" ] && [ -f "$legacy_env" ]; then subpage_env=$legacy_env; fi
        if [ -f "$subpage_env" ] && [ "$(env_get "$subpage_env" REMNAWAVE_PANEL_URL)" != "https://$DOMAIN" ]; then
            die "$(t "В $SUBPAGE_DIR настроена другая панель." "A different panel is configured in $SUBPAGE_DIR.")"
        fi
        if [ -f "$legacy_env" ]; then
            if [ "$subpage_env" = "$legacy_env" ]; then
                extended_save_private "$SUBPAGE_DIR/.env" <"$legacy_env"
            elif ! cmp -s "$subpage_env" "$legacy_env"; then
                die "$(t "Файлы .env и service.env в $SUBPAGE_DIR различаются." "The .env and service.env files in $SUBPAGE_DIR differ.")"
            fi
            if [ -f "$SUBPAGE_DIR/docker-compose.yml" ]; then
                sed -i 's/^    env_file: service\.env$/    env_file: .env/' "$SUBPAGE_DIR/docker-compose.yml"
            fi
            rm -f -- "$legacy_env"
        fi
    fi
}

extended_ask_domain() {
    local prompt=$1 domain
    shift
    while :; do
        domain=$(ask "$prompt")
        domain=$(printf '%s' "$domain" | tr '[:upper:]' '[:lower:]')
        domain=${domain%.}
        if valid_domain "$domain" && ! printf '%s\n' "$@" | grep -Fx -- "$domain" >/dev/null; then
            if check_dns "$domain"; then printf '%s\n' "$domain"; return; fi
        else
            warn "$(t 'Укажите отдельное DNS-имя для этого сервиса.' 'Enter a separate DNS name for this service.')"
        fi
    done
}

extended_prepare() {
    # The backend reaches the node's management API through the host's lo.
    info "$(t 'Укажите два DNS-имени этого сервера. Для общего домена панели и ноды отключите CDN-прокси.' 'Point two DNS names at this server. Disable CDN proxying for the shared panel and node domain.')"
    choose_channel
    ask_domain
    NODE_DOMAIN=$DOMAIN
    PANEL_BASE_PATH="/$(openssl rand -hex 16)/" ||
        die "$(t 'Не удалось создать случайный путь панели.' 'Could not generate the dashboard path.')"
    SUB_DOMAIN=$(extended_ask_domain "$(t 'Домен страницы подписки (например sub.example.com): ' 'Subscription page domain (for example sub.example.com): ')" "$DOMAIN")
    APP_PORT=$(free_port 3000)
    SUB_PORT=$(free_port 3010 "$APP_PORT")
}

extended_summary() {
    printf '  %s https://%s/\n' "$(t 'Сайт:' 'Cover site:')" "$NODE_DOMAIN"
    printf '  %s https://%s (Docker)\n' "$(t 'Страница подписки:' 'Subscription page:')" "$SUB_DOMAIN"
    printf '  %s %s:%s (VLESS REALITY), 127.0.0.1:%s (%s)\n' \
        "$(t 'Нода:' 'Node:')" "$NODE_DOMAIN" 443 "$NODE_PORT" "$(t 'управление' 'management')"
}

extended_preflight() {
    local port
    for port in "$APP_PORT" "$SUB_PORT" "$NODE_PORT" "$XRAY_PORT" "$STEAL_TLS_PORT"; do
        if port_busy "$port"; then
            die "$(t "Освободите TCP-порт $port." "Free TCP port $port before continuing.")"
        fi
    done
    for port in "$XRAY_PORT" "$STEAL_TLS_PORT"; do
        if [ "$APP_PORT" = "$port" ] || [ "$SUB_PORT" = "$port" ]; then
            die "$(t 'Внутренние порты панели, подписки и REALITY должны различаться.' 'The panel, subscription page, and REALITY require distinct internal ports.')"
        fi
    done
    ensure_docker
    if ! docker info >/dev/null 2>&1; then run systemctl start docker; fi
    extended_require_no_node
    have jq || pkg_install jq
}

extended_require_no_node() {
    local images
    if systemctl cat gowave-node.service >/dev/null 2>&1 ||
        systemctl cat remnanode.service >/dev/null 2>&1 ||
        [ -e /opt/gowave-node/.env ] || [ -e /opt/gowave-node/gowave-node ] ||
        [ -e /opt/remnanode/remnanode ] || [ -e /opt/remnanode/gowave-node ]; then
        die "$(t 'На сервере уже установлена нода.' 'A node is already installed on this server.')"
    fi
    images=$(docker ps -a --format '{{.Image}}') ||
        die "$(t 'Не удалось проверить существующие Docker-контейнеры.' 'Could not check the existing Docker containers.')"
    if grep -Eq '(^|/)(remnawave/node|gowave-node)(:|@|$)' <<<"$images"; then
        die "$(t 'На сервере уже есть контейнер ноды.' 'A node container already exists on this server.')"
    fi
}

extended_finish() {
    if [ "$DOMAIN" = "$NODE_DOMAIN" ] && [[ -z $PANEL_BASE_PATH || $PANEL_BASE_PATH = / ]]; then
        die "$(t 'Для панели нужен отдельный путь, так как / занят сайтом.' 'The cover site uses /. Configure a separate dashboard path.')"
    fi

    wait_healthy "$APP_PORT" || die "$(t 'Панель не отвечает локально.' 'The panel is not healthy locally.')"
    if ! { [ -f "$NODE_FIREWALL_UNIT" ] && have nft && nft list table inet gowave_node_local >/dev/null 2>&1 &&
        systemctl is-active --quiet gowave-node && port_busy "$XRAY_PORT" &&
        [ -f "$SUBPAGE_DIR/docker-compose.yml" ] && extended_subpage_healthy; }; then
        have jq || pkg_install jq
        ensure_docker
        if ! docker info >/dev/null 2>&1; then run systemctl start docker; fi
        check_web_ports false || die "$(t 'Освободите порты 80/443.' 'Free ports 80/443 before continuing.')"
        extended_stage_site
        extended_register_admin
        extended_configure_nginx
        if [ ! -f "$NODE_FIREWALL_UNIT" ]; then extended_require_no_node; fi
        extended_firewall
        if ! systemctl is-active --quiet gowave-node; then
            (
                export GOWAVE_NODE_INIT=systemd GOWAVE_NODE_INSTALL_DIR=/opt/gowave-node
                export GOWAVE_NODE_SYSTEMD_DIR=/etc/systemd/system
                install_node_for_panel "$NODE_PORT"
            ) || die "$(t 'Установка ноды прервана. Повторите запуск с тем же флагом.' 'Node installation failed. Retry with the same flag.')"
        fi
        extended_configure_api
        extended_wait_https
        extended_install_subpage
    fi

    print_done
    extended_summary
    info "$(t 'При создании пользователя назначьте ему сквад Gowave Reality.' 'Assign users to the Gowave Reality squad when creating them.')"
}

# ---------------------------------------------------------------- Nginx stream and HTTPS backends

extended_apply_nginx() {
    local backup file
    backup=$(mktemp -d "$WORK/nginx.XXXXXX")
    for file in "$NGINX_MAIN_CONF" "$NGINX_SITE" "$NGINX_STREAM_SITE"; do
        if [ -f "$file" ]; then cp -p "$file" "$backup/${file##*/}"; fi
    done
    if (
        install -m 0644 "$WORK/nginx-http" "$NGINX_SITE" &&
        if [ -f "$WORK/nginx-stream" ]; then
            install -m 0644 "$WORK/nginx-stream" "$NGINX_STREAM_SITE" &&
                { grep -qxF "include $NGINX_STREAM_SITE;" "$NGINX_MAIN_CONF" ||
                    printf '\ninclude %s;\n' "$NGINX_STREAM_SITE" >>"$NGINX_MAIN_CONF"; }
        fi &&
        nginx -t &&
        systemctl enable nginx &&
        systemctl reload-or-restart nginx
    ) >>"$LOG" 2>&1; then
        return
    fi

    for file in "$NGINX_MAIN_CONF" "$NGINX_SITE" "$NGINX_STREAM_SITE"; do
        if [ -f "$backup/${file##*/}" ]; then
            cp -p "$backup/${file##*/}" "$file"
        else
            rm -f "$file"
        fi
    done
    systemctl reload nginx >>"$LOG" 2>&1 || true
    tail -n 15 "$LOG" >&2
    die "$(t 'Не удалось применить конфигурацию Nginx.' 'Could not apply the Nginx configuration.')"
}

extended_nginx_tls() {
    local site_domain=$1 upstream=${2:-}
    cat <<EOF
server {
    listen 127.0.0.1:$STEAL_TLS_PORT ssl$listen_opts proxy_protocol;
$http2
    server_name $site_domain;

    ssl_certificate /etc/letsencrypt/live/$DOMAIN/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/$DOMAIN/privkey.pem;
    ssl_protocols TLSv1.2 TLSv1.3;
    ssl_session_tickets off;
    set_real_ip_from 127.0.0.1;
    real_ip_header proxy_protocol;
    if (\$host != "$site_domain") { return 421; }
    if (\$ssl_server_name != \$host) { return 421; }

    gzip on;
    gzip_vary on;
    gzip_types application/javascript application/json application/manifest+json application/wasm application/xml image/svg+xml text/css text/javascript text/plain text/xml;
EOF

    if [ "$site_domain" = "$NODE_DOMAIN" ]; then
        cat <<EOF
    root $COVER_ROOT;
    index index.html;
    location = /.gowave-cover { return 404; }
    error_page 404 /404.html;
    location = /404.html { internal; }
EOF
    fi

    if [ -n "$upstream" ]; then
        cat <<EOF
    client_max_body_size 50M;
    proxy_http_version 1.1;
    proxy_set_header Host \$host;
    proxy_set_header X-Real-IP \$remote_addr;
    proxy_set_header X-Forwarded-For \$remote_addr;
    proxy_set_header X-Forwarded-Proto https;
    proxy_set_header Upgrade \$http_upgrade;
    proxy_set_header Connection \$gowave_connection_upgrade;
    proxy_read_timeout 1h;
    proxy_send_timeout 1h;
EOF
        if [ "$site_domain" = "$NODE_DOMAIN" ]; then
            # The backend knows the current dashboard prefix, including after a path change.
            cat <<EOF
    location /api/ { proxy_pass http://127.0.0.1:$upstream; }
    location / { try_files \$uri \$uri/ @dashboard; }
    location @dashboard {
        proxy_pass http://127.0.0.1:$upstream;
        proxy_intercept_errors on;
    }
EOF
        else
            printf '    location / { proxy_pass http://127.0.0.1:%s; }\n' "$upstream"
        fi
    else
        cat <<'EOF'
    location / { try_files $uri $uri/ =404; }
EOF
    fi
    printf '}\n\n'
}

extended_configure_nginx() {
    local build version listen6='' listen_opts='' http2=''
    local domains=("$DOMAIN" "$SUB_DOMAIN") cert_names=(-d "$DOMAIN" -d "$SUB_DOMAIN")
    # Resume older installations with their separately provisioned node hostname.
    if [ "$NODE_DOMAIN" != "$DOMAIN" ]; then
        domains+=("$NODE_DOMAIN")
        cert_names+=(-d "$NODE_DOMAIN")
    fi
    install_nginx
    build=$(nginx -V 2>&1)
    [[ $build == *--with-stream_ssl_preread_module* ]] ||
        die "$(t 'В Nginx отсутствует модуль stream_ssl_preread.' 'Nginx is missing the stream_ssl_preread module.')"
    if [[ $build == *--with-stream=dynamic* ]]; then
        if [ "$PKG" = apt ]; then pkg_install libnginx-mod-stream; else pkg_install nginx-mod-stream; fi
    fi
    if [ -f "$NGINX_STREAM_SITE" ]; then
        grep -qxF '# Managed by Gowave install-extended.sh' "$NGINX_STREAM_SITE" ||
            die "$(t "Конфигурация $NGINX_STREAM_SITE уже занята." "The configuration path $NGINX_STREAM_SITE is already in use.")"
    else
        mkdir -p "$ACME_ROOT"
        nginx_http_block "${domains[*]}" >"$WORK/nginx-http"
        extended_apply_nginx
    fi

    # Start HTTP-01 before the HTTPS front end so first issuance and renewals use
    # the same webroot. A single certificate covers all configured SNI names.
    open_firewall
    run certbot certonly --webroot -w "$ACME_ROOT" "${cert_names[@]}" \
        --cert-name "$DOMAIN" --non-interactive --agree-tos --register-unsafely-without-email --keep-until-expiring

    version=$(nginx -v 2>&1 | grep -oE '[0-9]+\.[0-9]+\.[0-9]+' | head -n 1)
    if version_ge "$version" 1.25.1; then http2='    http2 on;'; else listen_opts=' http2'; fi
    if [ -f /proc/net/if_inet6 ]; then listen6='        listen [::]:443;'; fi
    {
        nginx_http_block "${domains[*]}"
        cat <<'EOF'
map $http_upgrade $gowave_connection_upgrade {
    default upgrade;
    "" close;
}
EOF
        extended_nginx_tls "$DOMAIN" "$APP_PORT"
        extended_nginx_tls "$SUB_DOMAIN" "$SUB_PORT"
        if [ "$NODE_DOMAIN" != "$DOMAIN" ]; then extended_nginx_tls "$NODE_DOMAIN"; fi
    } >"$WORK/nginx-http"

    cat >"$WORK/nginx-stream" <<EOF
# Managed by Gowave install-extended.sh
stream {
    map \$ssl_preread_server_name \$gowave_tls_backend {
        default "";
EOF
    if [ "$NODE_DOMAIN" != "$DOMAIN" ]; then
        printf '        %s 127.0.0.1:%s;\n' "$DOMAIN" "$STEAL_TLS_PORT" >>"$WORK/nginx-stream"
    fi
    cat >>"$WORK/nginx-stream" <<EOF
        $SUB_DOMAIN 127.0.0.1:$STEAL_TLS_PORT;
        $NODE_DOMAIN 127.0.0.1:$XRAY_PORT;
    }
    server {
        listen 443;
$listen6
        ssl_preread on;
        proxy_pass \$gowave_tls_backend;
        proxy_protocol on;
    }
}
EOF
    extended_apply_nginx

    mkdir -p "$(dirname "$NGINX_RENEW_HOOK")"
    printf '#!/bin/sh\nnginx -t && systemctl reload nginx\n' >"$NGINX_RENEW_HOOK"
    chmod 0755 "$NGINX_RENEW_HOOK"
    systemctl enable --now certbot.timer >>"$LOG" 2>&1 ||
        systemctl enable --now certbot-renew.timer >>"$LOG" 2>&1 || true
}

# ---------------------------------------------------------------- selfsteal site and subscription page

COVER_ROOT=/var/www/gowave-cover
COVER_REV=4440c13ec6aaafc8e5528cdeb153f652f69f5380
SUBPAGE_IMAGE=remnawave/subscription-page:8.0.1@sha256:ba8445b1e0d1c170cf314686ef638b73cabf42a0c6217d027e6cb958ca161ca6

extended_stage_site() (
    local archive=$WORK/cover.tar.gz archive_dir=3x-ui-auto-nginx-$COVER_REV stage source code output
    if [ -e "$COVER_ROOT" ] || [ -L "$COVER_ROOT" ]; then
        if [ ! -L "$COVER_ROOT" ] && [ -s "$COVER_ROOT/index.html" ] &&
            [ -f "$COVER_ROOT/.gowave-cover" ] &&
            [ "$(cat "$COVER_ROOT/.gowave-cover")" = "$COVER_REV" ]; then
            if have restorecon; then run restorecon -R "$COVER_ROOT"; fi
            return 0
        fi
        die "$(t "Каталог $COVER_ROOT уже занят." "The directory $COVER_ROOT is already in use.")"
    fi

    have python3 || pkg_install python3
    have runuser || pkg_install util-linux
    info '© xPROMSx · github.com/xPROMSx/3x-ui-auto-nginx'
    run curl -fsSL --connect-timeout 15 --max-time 120 --retry 2 \
        -o "$archive" "https://codeload.github.com/xPROMSx/3x-ui-auto-nginx/tar.gz/$COVER_REV"
    printf '%s  %s\n' b8cf81e7766a63ebe791d859bbc5c24083a4c409b49027bfeafa210426242508 "$archive" |
        sha256sum --check --quiet ||
        die "$(t 'Контрольная сумма шаблонов сайта не совпала.' 'Cover site archive checksum mismatch.')"

    (umask 022; mkdir -p "$(dirname "$COVER_ROOT")")
    stage=$(mktemp -d "$COVER_ROOT.XXXXXX")
    trap 'rm -rf -- "$stage"' EXIT
    chmod 0711 "$stage"
    (
        umask 022
        run tar --no-same-owner --no-same-permissions -xzf "$archive" -C "$stage" \
            "$archive_dir/assets/cover-sites" "$archive_dir/LICENSE" \
            "$archive_dir/THIRD_PARTY_NOTICES.md" "$archive_dir/docs/NOTICE.md" "$archive_dir/LICENSES/LGPL-3.0.txt"
    )
    source=$stage/$archive_dir
    install -d -o nobody -m 0700 "$stage/render"
    local templates=(A1 A2 A3 B1 B2 B3)
    code=${templates[RANDOM % ${#templates[@]}]}
    # The upstream templates contain placeholders and must be rendered before serving.
    (cd "$stage" && run runuser -u nobody -- python3 -I -B "$source/assets/cover-sites/tools/generate.py" \
        --sites "$code" --out "$stage/render/site")

    output=$stage/render/site/$code
    [ -s "$output/index.html" ] && [ -z "$(find "$output" ! -type d ! -type f -print -quit)" ] ||
        die "$(t 'Не удалось подготовить файлы сайта.' 'Could not render the cover site files.')"
    install -d -m 0755 "$output/docs" "$output/LICENSES"
    install -m 0644 "$source/LICENSE" "$source/THIRD_PARTY_NOTICES.md" "$output/"
    install -m 0644 "$source/docs/NOTICE.md" "$output/docs/"
    install -m 0644 "$source/LICENSES/LGPL-3.0.txt" "$output/LICENSES/"
    printf '© xPROMSx · github.com/xPROMSx/3x-ui-auto-nginx\n\nSource: https://github.com/xPROMSx/3x-ui-auto-nginx/tree/%s/assets/cover-sites\n' \
        "$COVER_REV" >"$output/SOURCE.txt"
    printf '%s\n' "$COVER_REV" >"$output/.gowave-cover"
    chown -R root:root "$output"
    find "$output" -type d -exec chmod 0755 {} +
    find "$output" -type f -exec chmod 0644 {} +
    mv -T -- "$output" "$COVER_ROOT"
    if have restorecon; then run restorecon -R "$COVER_ROOT"; fi
)

extended_wait_https() {
    local attempt
    info "$(t 'Ожидаю сертификаты HTTPS для панели и сайта' 'Waiting for HTTPS certificates for the panel and cover site')"
    for ((attempt = 0; attempt < 30; attempt++)); do
        if curl -fsS --noproxy '*' --max-time 4 --resolve "$DOMAIN:443:127.0.0.1" \
            "https://$DOMAIN/api/system/health" >/dev/null 2>&1 &&
            curl -fsS --noproxy '*' --max-time 4 --resolve "$DOMAIN:443:127.0.0.1" \
                "https://$DOMAIN$PANEL_BASE_PATH" -o "$WORK/dashboard.html" 2>/dev/null &&
            grep -Fq "<base href=\"$PANEL_BASE_PATH\" data-gowave-base" "$WORK/dashboard.html" &&
            curl -fsS --noproxy '*' --max-time 4 --resolve "$NODE_DOMAIN:443:127.0.0.1" \
                "https://$NODE_DOMAIN/" -o "$WORK/cover.html" 2>/dev/null &&
            cmp -s "$COVER_ROOT/index.html" "$WORK/cover.html"; then
            return 0
        fi
        sleep 2
    done
    die "$(t 'Панель или сайт не открываются по HTTPS. Проверьте DNS и журнал Nginx.' 'The panel or cover site failed HTTPS verification. Check DNS and the Nginx journal.')"
}

extended_install_subpage() {
    local attempts
    info "$(t 'Запускаю страницу подписки' 'Starting the subscription page')"
    install -d -m 0700 "$SUBPAGE_DIR"
    extended_subpage_token
    (
        umask 077
        cat >"$WORK/subpage-compose.yml" <<EOF
name: gowave-subpage
services:
  subpage:
    image: $SUBPAGE_IMAGE
    container_name: gowave-subpage
    restart: unless-stopped
    ports:
      - "127.0.0.1:$SUB_PORT:3010"
    extra_hosts:
      - "$DOMAIN:host-gateway"
    env_file: .env
    logging:
      driver: json-file
      options:
        max-size: "10m"
        max-file: "3"
EOF
        extended_save_private "$SUBPAGE_DIR/.env" <<EOF
APP_PORT=3010
REMNAWAVE_PANEL_URL=https://$DOMAIN
REMNAWAVE_API_TOKEN=$SUBPAGE_TOKEN
TRUST_PROXY=1
EOF
    )
    install -m 0600 "$WORK/subpage-compose.yml" "$SUBPAGE_DIR/docker-compose.yml"
    (cd "$SUBPAGE_DIR" && run docker compose up -d --wait --wait-timeout 180)

    # A CORS preflight reaches the app through Nginx without needing a user subscription.
    for ((attempts = 0; attempts < 30; attempts++)); do
        if extended_subpage_healthy; then return 0; fi
        sleep 2
    done
    die "$(t 'Страница подписки не прошла проверку через HTTPS. Проверьте Nginx и контейнер подписки.' 'The subscription page failed HTTPS verification. Check Nginx and the subscription container.')"
}
extended_subpage_healthy() {
    local status
    status=$(curl -sS --noproxy '*' --max-time 4 --resolve "$SUB_DOMAIN:443:127.0.0.1" \
        -o /dev/null -w '%{http_code}' -X OPTIONS -H "Origin: https://$SUB_DOMAIN" \
        -H 'Access-Control-Request-Method: GET' "https://$SUB_DOMAIN/" 2>/dev/null) &&
        [ "$status" = 204 ]
}

# The inet input hook protects both IPv4 and IPv6, including on hosts with no
# other active firewall. Replace only Gowave's table in a single transaction.
extended_firewall() {
    local nft rules drop_in=${NODE_FIREWALL_UNIT%/*}
    have nft || pkg_install nftables
    nft=$(command -v nft)
    rules="add table inet gowave_node_local; delete table inet gowave_node_local;"
    rules+=" add table inet gowave_node_local;"
    rules+=" add chain inet gowave_node_local input { type filter hook input priority -150; policy accept; };"
    rules+=" add rule inet gowave_node_local input iifname != \"lo\" tcp dport $NODE_PORT counter drop"

    # Apply before installation starts the daemon, and reapply before every
    # service start. The port in the unit takes precedence over the node's .env.
    run "$nft" "$rules"
    install -d -m 0755 "$drop_in"
    cat >"$WORK/node-loopback.conf" <<UNIT
[Unit]
After=nftables.service ufw.service firewalld.service

[Service]
Environment=NODE_PORT=$NODE_PORT
ExecStartPre=+$nft "${rules//\"/\\\"}"
UNIT
    install -m 0644 "$WORK/node-loopback.conf" "$drop_in/.90-gowave-loopback.conf.new"
    mv -f "$drop_in/.90-gowave-loopback.conf.new" "$NODE_FIREWALL_UNIT"
    run systemctl daemon-reload
}

# Write secrets atomically so a retry never reads a partially written file.
extended_save_private() {
    local output=$1 temporary
    temporary=$(mktemp "$output.XXXXXX")
    cat >"$temporary"
    mv -f "$temporary" "$output"
}

extended_api() {
    local method=$1 route=$2 body=${3:-} status
    local args=(-q --noproxy '*' -sS --connect-timeout 3 --max-time 15
        -o "$WORK/api-response" -w '%{http_code}' -X "$method")
    if [ -f "$WORK/api-auth" ]; then args+=(-H "@$WORK/api-auth"); fi
    if [ -n "$body" ]; then args+=(-H 'Content-Type: application/json' --data-binary @-); fi
    status=$(printf '%s' "$body" | curl "${args[@]}" "http://127.0.0.1:$APP_PORT/api$route") ||
        die "$(t 'API панели недоступен' 'The panel API is unavailable') ($method $route)"
    [[ $status = 2[0-9][0-9] ]] ||
        die "$(t 'Ошибка запроса к API панели' 'Panel API request failed') ($method $route, HTTP $status)"
    EXT_API_BODY=$(cat "$WORK/api-response")
}

extended_register_admin() {
    local account method username password jwt
    extended_api GET /auth/status
    if jq -e '.response.isRegisterAllowed == true' >/dev/null <<<"$EXT_API_BODY"; then
        method=register
        username=admin_$(openssl rand -hex 5)
        # Match the password requirements of the web onboarding form.
        password=Gw4-$(openssl rand -hex 20)
        info "$(t 'Сохраните данные для входа в панель. Они показываются один раз.' 'Keep these panel credentials. They are shown once.')"
        printf '  %s %s\n  %s %s\n' "$(t 'Логин:' 'Username:')" "$username" "$(t 'Пароль:' 'Password:')" "$password"
    else
        method=login
        info "$(t 'Войдите в панель, чтобы продолжить установку.' 'Sign in to the panel to resume installation.')"
        username=$(ask "$(t 'Логин администратора: ' 'Admin username: ')")
        printf '%s' "$(t 'Пароль администратора: ' 'Admin password: ')" >&2
        IFS= read -rs password <&3 || true
        printf '\n' >&2
        [ -n "$username" ] && [ -n "$password" ] ||
            die "$(t 'Для продолжения нужны логин и пароль.' 'A username and password are required to resume.')"
    fi
    # Keep the password in memory and send it through stdin, including to jq.
    account=$(printf '%s\0%s' "$username" "$password" | jq -cRs 'split("\u0000") | {username: .[0], password: .[1]}')
    extended_api POST "/auth/$method" "$account"
    EXT_ADMIN_USER=$username
    jwt=$(jq -er '.response.accessToken | select(type == "string" and test("^[A-Za-z0-9._-]+$"))' <<<"$EXT_API_BODY")
    printf 'Authorization: Bearer %s\n' "$jwt" | extended_save_private "$WORK/api-auth"
}

extended_configure_profile() {
    local name='Gowave Reality' tag='GOWAVE_VLESS_REALITY' profile request short_id
    extended_api GET /config-profiles
    profile=$(jq -ce --arg name "$name" '.response.configProfiles | map(select(.name == $name)) | first // {}' <<<"$EXT_API_BODY")
    if [[ $profile == '{}' ]]; then
        extended_api GET /system/tools/x25519/generate
        short_id=$(openssl rand -hex 8)
        request=$(jq -ce --arg name "$name" --arg tag "$tag" --arg domain "$NODE_DOMAIN" \
            --argjson port "$XRAY_PORT" --arg target "127.0.0.1:$STEAL_TLS_PORT" --arg sid "$short_id" '
            {
                name: $name,
                config: {
                    log: {loglevel: "warning"},
                    inbounds: [{
                        tag: $tag,
                        port: $port,
                        listen: "127.0.0.1",
                        protocol: "vless",
                        settings: {clients: [], decryption: "none"},
                        streamSettings: {
                            network: "tcp",
                            security: "reality",
                            sockopt: {acceptProxyProtocol: true},
                            realitySettings: {
                                show: false,
                                xver: 1,
                                target: $target,
                                serverNames: [$domain],
                                privateKey: (.response.keypairs[0].privateKey | strings | select(length == 43)),
                                shortIds: [$sid]
                            }
                        }
                    }],
                    outbounds: [
                        {protocol: "freedom", tag: "DIRECT"},
                        {protocol: "blackhole", tag: "BLOCK"}
                    ],
                    routing: {
                        domainStrategy: "IPOnDemand",
                        rules: [{
                            type: "field",
                            ip: ["127.0.0.0/8", "::1/128", "169.254.0.0/16", "fe80::/10"],
                            outboundTag: "BLOCK"
                        }]
                    }
                }
            }' <<<"$EXT_API_BODY")
        extended_api POST /config-profiles "$request"
        profile=$(jq -ce '.response' <<<"$EXT_API_BODY")
    fi
    EXT_PROFILE_UUID=$(jq -er '.uuid | strings' <<<"$profile")
    EXT_INBOUND_UUID=$(jq -er --arg tag "$tag" --arg domain "$NODE_DOMAIN" \
        --argjson port "$XRAY_PORT" --arg target "127.0.0.1:$STEAL_TLS_PORT" '
        .inbounds[] | select(.tag == $tag and .type == "vless" and .security == "reality" and .port == $port)
        | select(
            .rawInbound.listen == "127.0.0.1"
            and .rawInbound.streamSettings.sockopt.acceptProxyProtocol == true
            and .rawInbound.streamSettings.realitySettings.xver == 1
            and .rawInbound.streamSettings.realitySettings.target == $target
            and (.rawInbound.streamSettings.realitySettings.serverNames | index($domain)))
        | .uuid' <<<"$profile") ||
        die "$(t 'Профиль Gowave Reality не соответствует параметрам установки.' 'The Gowave Reality profile does not match the installation settings.')"
}

extended_configure_node() {
    local name='Gowave Local' node node_uuid attempt
    extended_api GET /nodes
    node=$(jq -ce --arg name "$name" '.response | map(select(.name == $name)) | first // {}' <<<"$EXT_API_BODY")
    if [[ $node == '{}' ]]; then
        extended_api POST /nodes "$(jq -nc --arg name "$name" --argjson port "$NODE_PORT" \
            --arg profile "$EXT_PROFILE_UUID" --arg inbound "$EXT_INBOUND_UUID" '
            {name: $name, address: "127.0.0.1", port: $port, countryCode: "XX",
             configProfile: {activeConfigProfileUuid: $profile, activeInbounds: [$inbound]}}')"
        node=$(jq -ce '.response' <<<"$EXT_API_BODY")
    fi
    node_uuid=$(jq -er --argjson port "$NODE_PORT" --arg profile "$EXT_PROFILE_UUID" --arg inbound "$EXT_INBOUND_UUID" '
        select(.address == "127.0.0.1" and .port == $port and .isDisabled == false
            and .configProfile.activeConfigProfileUuid == $profile
            and any(.configProfile.activeInbounds[]; .uuid == $inbound)) | .uuid' <<<"$node") ||
        die "$(t 'Нода Gowave Local не соответствует параметрам установки.' 'The Gowave Local node does not match the installation settings.')"
    for ((attempt = 0; attempt < 30; attempt++)); do
        extended_api GET "/nodes/$node_uuid"
        if jq -e '.response.isConnected == true' >/dev/null <<<"$EXT_API_BODY" && port_busy "$XRAY_PORT"; then
            return 0
        fi
        sleep 2
    done
    die "$(t 'Нода не запустила Reality. Проверьте journalctl -u gowave-node и journalctl -u gowave.' 'The node did not start Reality. Check journalctl -u gowave-node and journalctl -u gowave.')"
}

extended_configure_host_and_squad() {
    local name='Gowave Reality' host squad
    extended_api GET /hosts
    host=$(jq -ce --arg name "$name" '.response | map(select(.remark == $name)) | first // {}' <<<"$EXT_API_BODY")
    if [[ $host == '{}' ]]; then
        extended_api POST /hosts "$(jq -nc --arg name "$name" --arg domain "$NODE_DOMAIN" \
            --arg profile "$EXT_PROFILE_UUID" --arg inbound "$EXT_INBOUND_UUID" '
            {remark: $name, address: $domain, port: 443, sni: $domain, fingerprint: "chrome",
             inbound: {configProfileUuid: $profile, configProfileInboundUuid: $inbound}}')"
    elif ! jq -e --arg domain "$NODE_DOMAIN" --arg inbound "$EXT_INBOUND_UUID" '
        .address == $domain and .port == 443 and .inbound.configProfileInboundUuid == $inbound
        and .isDisabled == false' >/dev/null <<<"$host"; then
        die "$(t 'Хост Gowave Reality не соответствует параметрам установки.' 'The Gowave Reality host does not match the installation settings.')"
    fi

    extended_api GET /internal-squads
    squad=$(jq -ce --arg name "$name" '.response.internalSquads | map(select(.name == $name)) | first // {}' <<<"$EXT_API_BODY")
    if [[ $squad == '{}' ]]; then
        extended_api POST /internal-squads "$(jq -nc --arg name "$name" --arg inbound "$EXT_INBOUND_UUID" \
            '{name: $name, inbounds: [$inbound]}')"
    elif ! jq -e --arg inbound "$EXT_INBOUND_UUID" 'any(.inbounds[]; .uuid == $inbound)' >/dev/null <<<"$squad"; then
        die "$(t 'В скваде Gowave Reality нет созданного inbound.' 'The Gowave Reality squad does not contain the configured inbound.')"
    fi
}

extended_subpage_token() {
    local name="gowave-subpage-${EXT_ADMIN_USER#admin_}" orphaned uuid
    SUBPAGE_TOKEN=$(env_get "$SUBPAGE_DIR/.env" REMNAWAVE_API_TOKEN)
    if [ -z "$SUBPAGE_TOKEN" ]; then
        # The API returns the token only once. If a previous run stopped before
        # saving it, revoke the token carrying our installation's unique name.
        extended_api GET /tokens
        orphaned=$(jq -r --arg name "$name" '.response.tokens[] | select(.name == $name) | .uuid' <<<"$EXT_API_BODY")
        while IFS= read -r uuid; do
            if [ -n "$uuid" ]; then extended_api DELETE "/tokens/$uuid"; fi
        done <<<"$orphaned"
        extended_api POST /tokens "$(jq -nc --arg name "$name" '
            {name: $name, expiresInDays: 3650, scopes: [
                "subscription-page-configs:list", "subscription-page-configs:get",
                "subscriptions:subpage-config", "system:metadata", "users:by-username"
            ]}')"
        SUBPAGE_TOKEN=$(jq -er '.response.token | select(type == "string" and test("^[A-Za-z0-9._-]+$"))' <<<"$EXT_API_BODY")
    fi
    [[ $SUBPAGE_TOKEN =~ ^[A-Za-z0-9._-]+$ ]] ||
        die "$(t 'Файл токена страницы подписки повреждён.' 'The subscription page token file is invalid.')"
}

extended_configure_api() {
    info "$(t 'Настраиваю профиль VLESS REALITY, ноду, хост и сквад в панели' 'Setting up the VLESS REALITY profile, node, host, and squad in the panel')"
    extended_configure_profile
    extended_configure_host_and_squad
    extended_configure_node
}
