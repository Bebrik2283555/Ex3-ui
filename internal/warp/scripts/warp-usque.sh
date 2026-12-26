#!/bin/bash
set -euo pipefail
touch /run/warp-install.lock
trap 'rm -f /run/warp-install.lock' EXIT

USQUE_BIN=/usr/local/bin/usque
USQUE_VER=4.2.1
USQUE_DIR=/etc/usque
USQUE_CONF=$USQUE_DIR/config.json
IFACE=warp
TABLE=10000

# Настройки из панели (пишутся до запуска установщика): лимит задержки,
# интервал сторожа, цель проверки и автосмена IP.
[ -f /etc/usque/warp.env ] && . /etc/usque/warp.env
MAX_LATENCY="${MAX_LATENCY:-5}"

# Telegram DC / MTProto ranges (IPv4)
TG_NETS="91.108.0.0/16 149.154.160.0/20 95.161.64.0/20 185.76.151.0/24 185.64.92.0/22 91.105.192.0/23 194.169.233.0/24 194.102.202.0/24"

apt-get update -y
DEBIAN_FRONTEND=noninteractive apt-get install -y cron curl unzip iproute2 iptables ca-certificates dnsutils openssl 2>/dev/null || \
  DEBIAN_FRONTEND=noninteractive apt-get install -y cron curl unzip iproute2 iptables ca-certificates openssl
systemctl enable --now cron 2>/dev/null || systemctl enable --now crond 2>/dev/null || true

wg-quick down warp 2>/dev/null || true
systemctl disable --now wg-quick@warp 2>/dev/null || true
systemctl stop usque 2>/dev/null || true
ip link set dev warp down 2>/dev/null || true
ip link del dev warp 2>/dev/null || true
ip rule del to 91.108.0.0/16 table $TABLE priority 100 2>/dev/null || true
ip rule del fwmark $TABLE table $TABLE priority 99 2>/dev/null || true

if [ ! -x "$USQUE_BIN" ]; then
  TMP_DIR=$(mktemp -d)
  case "$(uname -m)" in
    x86_64|amd64)
      USQUE_ARCH=amd64
      EXPECTED_HASH="4117e20695078af9c11edecd1a826c009bbc7ea0b7f64458612b4198910bc313"
      ;;
    aarch64|arm64)
      USQUE_ARCH=arm64
      EXPECTED_HASH="c88b061c2a567f30813d7505637d1fb6fe7ec5898b5b61fd05122409fa5ad925"
      ;;
    *)
      echo "ERROR: usque не поддерживает архитектуру $(uname -m)" >&2
      exit 1
      ;;
  esac
  curl -fsSL -o "$TMP_DIR/usque.zip" \
    "https://github.com/Diniboy1123/usque/releases/download/v${USQUE_VER}/usque_${USQUE_VER}_linux_${USQUE_ARCH}.zip"

  ACTUAL_HASH=$(sha256sum "$TMP_DIR/usque.zip" | awk '{print $1}')
  if [ "$ACTUAL_HASH" != "$EXPECTED_HASH" ]; then
    echo "ERROR: Checksum mismatch for usque.zip!" >&2
    rm -rf "$TMP_DIR"
    exit 1
  fi

  unzip -o "$TMP_DIR/usque.zip" -d "$TMP_DIR" >/dev/null
  install -m 0755 "$TMP_DIR/usque" "$USQUE_BIN"
  rm -rf "$TMP_DIR"
fi
$USQUE_BIN version 2>/dev/null || true

mkdir -p "$USQUE_DIR"

get_country() {
  local iface="${1:-}"
  local c=""
  if [ -n "$iface" ]; then
    c="$(curl -4 --interface "$iface" -s --max-time 5 https://1.1.1.1/cdn-cgi/trace 2>/dev/null | awk -F= '/loc=/{print $2}' || true)"
  else
    c="$(curl -4 -s --max-time 5 https://1.1.1.1/cdn-cgi/trace 2>/dev/null | awk -F= '/loc=/{print $2}' || true)"
  fi
  c="$(echo "$c" | tr -d '\r\n ')"
  if ! [[ "$c" =~ ^[A-Za-z]{2}$ ]]; then
    if [ -n "$iface" ]; then
      c="$(curl -4 --interface "$iface" -s --max-time 5 https://ipinfo.io/country 2>/dev/null || true)"
    else
      c="$(curl -4 -s --max-time 5 https://ipinfo.io/country 2>/dev/null || true)"
    fi
    c="$(echo "$c" | tr -d '\r\n ')"
  fi
  if [[ "$c" =~ ^[A-Za-z]{2}$ ]]; then
    echo "$c"
  else
    echo ""
  fi
}

get_ip() {
  local iface="${1:-}"
  local ip=""
  if [ -n "$iface" ]; then
    ip="$(curl --interface "$iface" -4 -s --max-time 5 https://api.ipify.org 2>/dev/null || true)"
    ip="$(echo "$ip" | tr -d '\r\n ')"
    if ! [[ "$ip" =~ ^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
      ip="$(curl -4 --interface "$iface" -s --max-time 5 https://1.1.1.1/cdn-cgi/trace 2>/dev/null | awk -F= '/ip=/{print $2}' || true)"
      ip="$(echo "$ip" | tr -d '\r\n ')"
    fi
  else
    ip="$(curl -4 -s --max-time 5 https://api.ipify.org 2>/dev/null || true)"
    ip="$(echo "$ip" | tr -d '\r\n ')"
    if ! [[ "$ip" =~ ^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
      ip="$(curl -4 -s --max-time 5 https://1.1.1.1/cdn-cgi/trace 2>/dev/null | awk -F= '/ip=/{print $2}' || true)"
      ip="$(echo "$ip" | tr -d '\r\n ')"
    fi
  fi
  if [[ "$ip" =~ ^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
    echo "$ip"
  else
    echo "не удалось определить"
  fi
}

install_api_helper() {
  cat > /usr/local/bin/warp-api-host.sh <<'APIEOF'
#!/bin/bash
# Keeps api.cloudflareclient.com pinned in /etc/hosts only to addresses that
# present a certificate valid for that name. WARP endpoint IPs (162.159.192.0/24,
# 188.114.96.0/22) are not API hosts on every network: some providers answer
# them with a foreign certificate and usque registration dies with a TLS error.
#
# A loopback pin (::1 api.cloudflareclient.com) is deliberately not used: on a
# host that serves TLS on [::1]:443 (e.g. a panel inbound) it makes the client
# talk to that listener instead of Cloudflare.
set -uo pipefail

NAME=api.cloudflareclient.com
IPS_FILE=/etc/usque/api_ips.txt
MODE="${1:-probe}"

log() { echo "$(date '+%F %T') [api-host] $*"; }

clean_hosts() {
  # The temp file must live outside /etc: the panel sandbox mounts /etc
  # read-only and reopens only /etc/hosts, so a temp beside it fails and the
  # cleanup would silently do nothing (pins then pile up on every rotation).
  local tmp
  tmp=$(mktemp /tmp/ex3-hosts.XXXXXX 2>/dev/null) || return 0
  awk -v n="$NAME" '{ keep = 1; for (i = 2; i <= NF; i++) if ($i == n) keep = 0; if (keep) print }' \
    /etc/hosts > "$tmp" 2>/dev/null || { rm -f "$tmp"; return 0; }
  if [ -s "$tmp" ]; then cat "$tmp" > /etc/hosts; fi
  rm -f "$tmp"
}

pin_hosts() {
  local ip="${1:-}"
  clean_hosts
  [ -z "$ip" ] && return 0
  if ! [[ "$ip" =~ ^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
    log "некорректный IP: $ip"
    return 1
  fi
  echo "$ip $NAME" >> /etc/hosts
}

probe_ip() {
  local ip="$1" code
  [[ "$ip" =~ ^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+$ ]] || return 1
  code=$(curl -4 -s -o /dev/null -w '%{http_code}' --max-time 4 --resolve "$NAME:443:$ip" \
    "https://$NAME/v0a4471/reg" 2>/dev/null || true)
  code=$(printf '%s' "$code" | tr -dc '0-9' | tail -c 3)
  case "$code" in 2??|3??|4??) return 0 ;; esac
  return 1
}

collect_candidates() {
  {
    getent ahostsv4 "$NAME" 2>/dev/null | awk '{print $1}'
    for dns in 1.1.1.1 8.8.8.8 9.9.9.9; do
      command -v dig >/dev/null 2>&1 && dig +short +time=2 +tries=1 @"$dns" "$NAME" A 2>/dev/null
    done
    # Anycast API addresses first, the WARP endpoint pool as a last resort: it
    # only survives the certificate check where the network really routes it.
    echo "104.16.192.82"
    echo "104.16.194.82"
    echo "104.16.24.84"
    echo "162.159.192.1"
    echo "162.159.192.2"
    echo "188.114.96.1"
  } | grep -E '^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+$' | awk '!seen[$0]++'
}

probe() {
  local ip verified=()
  while read -r ip; do
    if probe_ip "$ip"; then
      verified+=("$ip")
      [ "${#verified[@]}" -ge 3 ] && break
    fi
  done < <(collect_candidates)
  mkdir -p "$(dirname "$IPS_FILE")" 2>/dev/null || true
  if [ "${#verified[@]}" -eq 0 ]; then
    pin_hosts ""
    rm -f "$IPS_FILE"
    log "нет IP с валидным сертификатом — работаем через системный DNS"
    return 1
  fi
  clean_hosts
  for ip in "${verified[@]}"; do echo "$ip $NAME" >> /etc/hosts; done
  printf '%s\n' "${verified[@]}" > "$IPS_FILE"
  log "API IP: ${verified[*]}"
}

case "$MODE" in
  probe) probe ;;
  clear) pin_hosts "" ;;
  pin) pin_hosts "${2:-}" ;;
  *) echo "usage: $0 probe|clear|pin <ip>" >&2; exit 2 ;;
esac
APIEOF
  chmod +x /usr/local/bin/warp-api-host.sh
}

setup_cf_api_host() {
  echo "--- Проверка доступности Cloudflare API (api.cloudflareclient.com) ---"
  install_api_helper
  /usr/local/bin/warp-api-host.sh probe || true
  WORKING_API_IPS=()
  if [ -s "$USQUE_DIR/api_ips.txt" ]; then
    mapfile -t WORKING_API_IPS < "$USQUE_DIR/api_ips.txt"
  fi
}

register_usque_config() {
  local target_conf="$1"
  local run_user="${2:-root}"
  local ok=0 out="" try_ip
  local ips=()

  rm -f "$target_conf" 2>/dev/null || true
  if [ -s "$USQUE_DIR/api_ips.txt" ]; then
    mapfile -t ips < "$USQUE_DIR/api_ips.txt"
  fi

  # Verified API addresses first; an empty pin means the plain system resolver.
  local -a pins=("${ips[@]}")
  pins+=("")

  for try_ip in "${pins[@]}"; do
    if [ -n "$try_ip" ]; then
      echo "  попытка регистрации через $try_ip..."
      /usr/local/bin/warp-api-host.sh pin "$try_ip" >/dev/null 2>&1 || true
    else
      echo "  попытка регистрации через системный DNS..."
      /usr/local/bin/warp-api-host.sh clear >/dev/null 2>&1 || true
    fi

    if [ "$run_user" = "root" ]; then
      out=$(GODEBUG="tlsmlkem=0,tlskyber=0" $USQUE_BIN register -a -c "$target_conf" 2>&1 || true)
    else
      out=$(su -s /bin/bash "$run_user" -c "GODEBUG=tlsmlkem=0,tlskyber=0 $USQUE_BIN register -a -c $target_conf" 2>&1 || true)
    fi

    if [ -s "$target_conf" ]; then
      ok=1
      echo "  регистрация успешно завершена (${try_ip:-системный DNS})"
      if [ -n "$try_ip" ] && [ -s "$USQUE_DIR/api_ips.txt" ]; then
        grep -vxF "$try_ip" "$USQUE_DIR/api_ips.txt" > "$USQUE_DIR/api_ips.txt.tmp" 2>/dev/null || true
        echo "$try_ip" | cat - "$USQUE_DIR/api_ips.txt.tmp" > "$USQUE_DIR/api_ips.txt" 2>/dev/null || true
        rm -f "$USQUE_DIR/api_ips.txt.tmp" 2>/dev/null || true
      fi
      break
    fi
    short_err="$(echo "$out" | grep -iE 'timeout|failed to register|refused|error' | tail -1)"
    [ -z "$short_err" ] && short_err="$out"
    echo "  попытка через ${try_ip:-системный DNS} не удалась ($short_err)"
    rm -f "$target_conf" 2>/dev/null || true
    sleep 1
  done

  if [ "$ok" -ne 1 ]; then
    /usr/local/bin/warp-api-host.sh clear >/dev/null 2>&1 || true
    echo "ОШИБКА: Не удалось зарегистрировать WARP через Cloudflare API!"
    echo "Вывод usque: $out"
    return 1
  fi
  return 0
}

setup_cf_api_host

if [ ! -s "$USQUE_CONF" ]; then
  echo "--- Регистрация WARP (MASQUE/QUIC) ---"
  register_usque_config "$USQUE_CONF" "root" || exit 1
fi

setup_routes_and_service() {
  cat > "$USQUE_DIR/up.sh" <<'EOF'
#!/bin/bash
TABLE=10000
NETS="91.108.0.0/16 149.154.160.0/20 95.161.64.0/20 185.76.151.0/24 185.64.92.0/22 91.105.192.0/23 194.169.233.0/24 194.102.202.0/24"
BREAKOUT="162.159.198.1"
[ -s /etc/usque/endpoint ] && BREAKOUT="$BREAKOUT $(tr '\n' ' ' < /etc/usque/endpoint)"
for k in endpoint_v4 endpoint_h2_v4; do
  ip=$(sed -n 's/.*"'"$k"'"[[:space:]]*:[[:space:]]*"\([0-9.]*\)".*/\1/p' /etc/usque/config.json 2>/dev/null | head -1)
  [ -n "$ip" ] && BREAKOUT="$BREAKOUT $ip"
done
BREAKOUT=$(printf '%s\n' $BREAKOUT | grep -E '^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+$' | awk '!seen[$0]++')

# Реальный IPv4-шлюз, чтобы трафик до WARP не ушёл в туннель (петля).
gw=$(ip -4 route show default | awk '/default/{print $3; exit}')
if [ -n "$gw" ]; then
  # Reconnects can run up.sh several times before ExecStopPost runs down.sh.
  for ip in $BREAKOUT; do
    ip route replace "$ip"/32 via "$gw" 2>/dev/null || continue
    grep -qxF "$ip" /run/warp-breakout-ips 2>/dev/null || echo "$ip" >> /run/warp-breakout-ips
  done
fi

ip route replace default dev warp table $TABLE
for n in $NETS; do
  ip rule del to $n table $TABLE priority 100 2>/dev/null || true
  ip rule add to $n table $TABLE priority 100
done
ip rule del fwmark $TABLE table $TABLE priority 99 2>/dev/null || true
ip rule add fwmark $TABLE table $TABLE priority 99
iptables -t nat -C POSTROUTING -o warp -j MASQUERADE 2>/dev/null || \
  iptables -t nat -A POSTROUTING -o warp -j MASQUERADE
iptables -t mangle -C POSTROUTING -o warp -p tcp --tcp-flags SYN,RST SYN -j TCPMSS --clamp-mss-to-pmtu 2>/dev/null || \
  iptables -t mangle -A POSTROUTING -o warp -p tcp --tcp-flags SYN,RST SYN -j TCPMSS --clamp-mss-to-pmtu
EOF
  chmod +x "$USQUE_DIR/up.sh"

  cat > "$USQUE_DIR/down.sh" <<'EOF'
#!/bin/bash
TABLE=10000
NETS="91.108.0.0/16 149.154.160.0/20 95.161.64.0/20 185.76.151.0/24 185.64.92.0/22 91.105.192.0/23 194.169.233.0/24 194.102.202.0/24"
for n in $NETS; do ip rule del to $n table $TABLE priority 100 2>/dev/null || true; done
ip rule del fwmark $TABLE table $TABLE priority 99 2>/dev/null || true
ip route flush table $TABLE 2>/dev/null || true
for ip in 162.159.198.1 162.159.198.2 $(cat /etc/usque/endpoint /run/warp-breakout-ips 2>/dev/null); do
  [ -n "$ip" ] && ip route del "$ip"/32 2>/dev/null || true
done
rm -rf /run/warp-breakout-ips /run/warp-healthy /run/warp-egress-ok /run/warp-rotated /run/warp-session.start /run/warp-dc.*
iptables -t nat -D POSTROUTING -o warp -j MASQUERADE 2>/dev/null || true
iptables -t mangle -D POSTROUTING -o warp -p tcp --tcp-flags SYN,RST SYN -j TCPMSS --clamp-mss-to-pmtu 2>/dev/null || true

ip link set dev warp down 2>/dev/null || true
ip link del dev warp 2>/dev/null || true
EOF
  chmod +x "$USQUE_DIR/down.sh"

  cat > "$USQUE_DIR/egress.sh" <<'EOF'
#!/bin/bash
# Shared IPv4 Telegram + YouTube + throughput egress quality check for warp-run / warp-watch / warp-rotate.
warp_http_ok() { case "$1" in 2??|3??|401|403) return 0;; *) return 1;; esac; }

warp_dc_tcp_ok() {
  local ip="$1" tout="${2:-2.5}"
  timeout "$tout" bash -c "exec 3<>/dev/tcp/$ip/443" 2>/dev/null
}

warp_is_rf_colo() {
  case "${1:-}" in DME|LED|SVO|VKO) return 0;; *) return 1;; esac
}

# Check SOCKS5 probe (used by make-before-break preflight and warp-info --bench).
warp_socks_egress_check() {
  local socks_addr="$1" allow_dme="${2:-0}" min_bps="${3:-400000}"
  WARP_EGRESS_DETAIL="ok"
  WARP_EGRESS_COLO=""

  local tr colo
  tr=$(curl --socks5-hostname "$socks_addr" -sS --connect-timeout 2 --max-time 3 "https://1.1.1.1/cdn-cgi/trace" 2>/dev/null || true)
  colo=$(printf '%s\n' "$tr" | awk -F= '/^colo=/{print $2; exit}' | tr -d '\r\n ')
  WARP_EGRESS_COLO="${colo:-?}"
  if [ -z "$colo" ]; then
    WARP_EGRESS_DETAIL="trace=none"
    return 1
  fi
  if warp_is_rf_colo "$colo" && [ "$allow_dme" != "1" ]; then
    WARP_EGRESS_DETAIL="colo=${colo}(rf-skip)"
    return 1
  fi

  local dcs="149.154.175.53 149.154.167.50 149.154.167.91 91.108.56.130"
  local tmpd ip pids="" bad_dcs=""
  tmpd=$(mktemp -d /run/warp-sdc.XXXXXX 2>/dev/null || echo "/tmp/warp-sdc.$$")
  mkdir -p "$tmpd"
  for ip in $dcs; do
    (
      local c
      c=$(curl --socks5 "$socks_addr" -s -o /dev/null -w '%{http_code}' --connect-timeout 2.2 --max-time 3 "http://$ip:80/" 2>/dev/null || true)
      warp_http_ok "${c:-000}" || [ "${c:-000}" = "404" ] && : > "$tmpd/$ip.ok"
    ) &
    pids="$pids $!"
  done
  wait $pids 2>/dev/null || true
  for ip in $dcs; do
    [ -e "$tmpd/$ip.ok" ] || bad_dcs="${bad_dcs:+$bad_dcs,}$ip"
  done
  rm -rf "$tmpd"
  trap - RETURN
  if [ -n "$bad_dcs" ]; then
    WARP_EGRESS_DETAIL="colo=${colo},dc_fail=${bad_dcs}"
    return 1
  fi

  local tme_res tme_code tme_size tme_time tme_lim=3.8
  warp_is_rf_colo "$colo" && tme_lim=1.8
  tme_res=$(curl --socks5-hostname "$socks_addr" -sS -o /dev/null \
    -w '%{http_code} %{size_download} %{time_total}' \
    --connect-timeout 2.5 --max-time 4.5 "https://t.me/s/telegram" 2>/dev/null) || tme_res="000 0 999"
  read -r tme_code tme_size tme_time <<< "${tme_res:-000 0 999}"
  if ! warp_http_ok "${tme_code:-000}" || [ "${tme_size:-0}" -lt 10000 ] || ! awk -v t="${tme_time:-999}" -v m="$tme_lim" 'BEGIN{exit !(t <= m)}'; then
    WARP_EGRESS_DETAIL="colo=${colo},t.me=${tme_code:-000}/${tme_size:-0}B/${tme_time:-999}s"
    return 1
  fi

  local yt_code
  yt_code=$(curl --socks5-hostname "$socks_addr" -sS -o /dev/null -w '%{http_code}' \
    --connect-timeout 2 --max-time 3 "https://www.youtube.com/generate_204" 2>/dev/null || true)
  if ! warp_http_ok "${yt_code:-000}"; then
    WARP_EGRESS_DETAIL="colo=${colo},t.me=${tme_code},yt=${yt_code:-000}"
    return 1
  fi

  if warp_is_rf_colo "$colo"; then
    [ "$allow_dme" = "1" ] && min_bps=1500000 || min_bps=2500000
  fi

  local sp_res sp_code sp_size sp_bps sp_time
  sp_res=$(curl --socks5-hostname "$socks_addr" -sS -o /dev/null \
    -w '%{http_code} %{size_download} %{speed_download} %{time_total}' \
    --connect-timeout 2 --max-time 4 "https://speed.cloudflare.com/__down?bytes=524288" 2>/dev/null) || sp_res="000 0 0 999"
  read -r sp_code sp_size sp_bps sp_time <<< "${sp_res:-000 0 0 999}"
  if [ "${sp_code:-000}" != "200" ] || [ "${sp_size:-0}" -lt 524288 ] || ! awk -v b="${sp_bps:-0}" -v m="$min_bps" 'BEGIN{exit !(b + 0 >= m + 0)}'; then
    WARP_EGRESS_DETAIL="colo=${colo},t.me=${tme_code},spd=${sp_bps:-0}Bps/${sp_size:-0}B"
    return 1
  fi

  local sp_mb
  sp_mb=$(awk -v b="${sp_bps:-0}" 'BEGIN{printf "%.2f", b/1048576}')
  WARP_EGRESS_DETAIL="colo=${colo},t.me=${tme_code}/${tme_time}s,yt=${yt_code},dc=4/4,${sp_mb}MB/s"
  return 0
}

warp_egress_check() {
  local mode="${1:-strict}"
  local iface="${IFACE:-warp}"
  local check_target="${CHECK_TARGET:-https://api.telegram.org/}"
  local max_lat="${MAX_LATENCY:-5}"
  local allow_dme="${WARP_ALLOW_DME:-0}"
  WARP_EGRESS_DETAIL="ok"
  WARP_EGRESS_COLO=""

  case "$check_target" in
    https://api.telegram.org*|https://t.me*) ;;
    *)
      local res code t
      res=$(curl --interface "$iface" -4 -sS -o /dev/null -w '%{http_code} %{time_total}' \
        --max-time "$((max_lat + 2))" "$check_target" 2>/dev/null) || res="000 999"
      read -r code t <<< "${res:-000 999}"
      WARP_EGRESS_DETAIL="target=${code:-000}"
      warp_http_ok "${code:-000}" || return 1
      awk -v t="${t:-999}" -v m="$max_lat" 'BEGIN{exit !(t <= m)}'
      return $?
      ;;
  esac

  local tr colo
  tr=$(curl --interface "$iface" -4 -sS --connect-timeout 2 --max-time 3 "https://1.1.1.1/cdn-cgi/trace" 2>/dev/null || true)
  colo=$(printf '%s\n' "$tr" | awk -F= '/^colo=/{print $2; exit}' | tr -d '\r\n ')
  WARP_EGRESS_COLO="${colo:-?}"

  # Fast fail on Russian Anycast ECMP PoPs before spending seconds on full checks:
  # DME reliably blackholes Telegram DC1/DC2/DC4 TCP SYN even when HTTP probes pass.
  if [ "$mode" = "strict" ] && warp_is_rf_colo "$colo" && [ "$allow_dme" != "1" ]; then
    WARP_EGRESS_DETAIL="colo=${colo}(rf-skip)"
    return 1
  fi
  if [ "$mode" = "strict" ] && [ "${WARP_SKIP_LHR:-0}" = "1" ] && [ "$colo" = "LHR" ]; then
    WARP_EGRESS_DETAIL="colo=LHR(slow-skip)"
    return 1
  fi
  if [ "$mode" = "strict" ] && [ "${WARP_SKIP_AMS:-0}" = "1" ] && [ "$colo" = "AMS" ]; then
    WARP_EGRESS_DETAIL="colo=AMS(arn-hunt)"
    return 1
  fi

  local min_dc_ok="${WARP_MIN_DC_OK:-4}"
  # Check all 4 Telegram DCs in parallel first (~0.25s) to catch partial PoP filtering immediately.
  local dcs="149.154.175.53 149.154.167.50 149.154.167.91 91.108.56.130"
  local tmpd ip pids="" bad_dcs="" dc_ok=0
  tmpd=$(mktemp -d /run/warp-dc.XXXXXX 2>/dev/null || echo "/tmp/warp-dc.$$")
  mkdir -p "$tmpd"
  trap 'rm -rf "$tmpd" 2>/dev/null || true' RETURN
  for ip in $dcs; do
    (
      if [ "$mode" = "watch" ]; then
        (warp_dc_tcp_ok "$ip" 2.5 || warp_dc_tcp_ok "$ip" 2.5) && : > "$tmpd/$ip.ok"
      else
        (warp_dc_tcp_ok "$ip" 2.5 || warp_dc_tcp_ok "$ip" 2.0) && : > "$tmpd/$ip.ok"
      fi
    ) &
    pids="$pids $!"
  done
  wait $pids 2>/dev/null || true
  for ip in $dcs; do
    if [ -e "$tmpd/$ip.ok" ]; then
      dc_ok=$((dc_ok + 1))
    else
      bad_dcs="${bad_dcs:+$bad_dcs,}$ip"
    fi
  done
  rm -rf "$tmpd"
  trap - RETURN
  if [ "$mode" = "watch" ] && warp_is_rf_colo "$colo" && [ "$allow_dme" != "1" ]; then
    WARP_EGRESS_DETAIL="colo=${colo}(rf-drifted),dc=${dc_ok}/4"
    return 1
  fi
  if [ "$mode" = "watch" ] && [ "$colo" = "LHR" ] && [ "$dc_ok" -lt 3 ]; then
    WARP_EGRESS_DETAIL="colo=LHR(partial),dc=${dc_ok}/4"
    return 1
  fi
  if [ "$dc_ok" -lt "$min_dc_ok" ]; then
    WARP_EGRESS_DETAIL="colo=${colo:-?},dc=${dc_ok}/4,dc_fail=${bad_dcs}"
    return 1
  fi

  local tme_res tme_code tme_size tme_time tme_max tme_conn tme_wait tme_lbl="t.me"
  tme_max=5.5
  tme_conn=3.5
  tme_wait=6.5
  if [ "$mode" = "strict" ]; then
    tme_max=4.2
    tme_conn=3
    tme_wait=4.8
    if warp_is_rf_colo "$colo" && [ "$allow_dme" != "1" ]; then
      tme_max=1.8
    fi
  fi
  tme_res=$(curl --interface "$iface" -4 -s -o /dev/null \
    -w '%{http_code} %{size_download} %{time_total}' \
    --connect-timeout "$tme_conn" --max-time "$tme_wait" "https://t.me/s/telegram" 2>/dev/null) || tme_res="000 0 999"
  read -r tme_code tme_size tme_time <<< "${tme_res:-000 0 999}"
  if ! warp_http_ok "${tme_code:-000}" || [ "${tme_size:-0}" -lt 10000 ] || ! awk -v t="${tme_time:-999}" -v m="$tme_max" 'BEGIN{exit !(t <= m)}'; then
    local fb_ok=0
    if [ "${tme_code:-000}" = "404" ] || { ! warp_is_rf_colo "$colo" && [ "${tme_code:-000}" = "000" ]; }; then
      local fb_res fb_c2 fb_s2 fb_t2
      fb_res=$(curl --interface "$iface" -4 -s -o /dev/null -w '%{http_code} %{size_download} %{time_total}' --connect-timeout 3 --max-time 4.5 "https://t.me/s/telegram" 2>/dev/null) || fb_res="000 0 999"
      read -r fb_c2 fb_s2 fb_t2 <<< "${fb_res:-000 0 999}"
      if warp_http_ok "${fb_c2:-000}" && [ "${fb_s2:-0}" -ge 10000 ] && awk -v t="${fb_t2:-999}" -v m="$tme_max" 'BEGIN{exit !(t <= m)}'; then
        tme_code="$fb_c2"; tme_size="$fb_s2"; tme_time="$fb_t2"; fb_ok=1
      elif { [ "$min_dc_ok" -le 2 ] || [ "$dc_ok" -ge 4 ]; } && ! warp_is_rf_colo "$colo"; then
        # When 149.154.167.99 (t.me) hiccups, verify api.telegram.org responds cleanly
        # rather than dropping a healthy 4/4 foreign PoP or fallback node.
        fb_res=$(curl --interface "$iface" -4 -s -o /dev/null -w '%{http_code} %{time_total}' --connect-timeout 2.5 --max-time 3.5 "https://api.telegram.org/" 2>/dev/null) || fb_res="000 999"
        read -r fb_c2 fb_t2 <<< "${fb_res:-000 999}"
        if warp_http_ok "${fb_c2:-000}" && awk -v t="${fb_t2:-999}" -v m="$tme_max" 'BEGIN{exit !(t <= m)}'; then
          tme_code="$fb_c2"; tme_time="$fb_t2"; tme_lbl="api"; fb_ok=1
        fi
      elif [ "$mode" = "watch" ] || [ "${tme_code:-000}" = "404" ]; then
        local fb_code
        fb_code=$(curl --interface "$iface" -4 -s -o /dev/null -w '%{http_code}' --connect-timeout 2.5 --max-time 3.5 "https://t.me/" 2>/dev/null || true)
        fb_res=$(curl --interface "$iface" -4 -s -o /dev/null -w '%{http_code} %{size_download} %{time_total}' --connect-timeout 2.5 --max-time 4 "https://telegram.org/" 2>/dev/null) || fb_res="000 0 999"
        read -r fb_c2 fb_s2 fb_t2 <<< "${fb_res:-000 0 999}"
        if warp_http_ok "${fb_c2:-000}" && [ "${fb_s2:-0}" -ge 5000 ] && { warp_http_ok "${fb_code:-000}" || [ "$mode" = "watch" ]; }; then
          tme_code="${fb_code:-$fb_c2}"; fb_ok=1
        fi
      fi
    fi
    if [ "$fb_ok" -ne 1 ]; then
      WARP_EGRESS_DETAIL="colo=${colo:-?},t.me=${tme_code:-000}/${tme_size:-0}B/${tme_time:-999}s"
      return 1
    fi
  fi

  local yt_code
  yt_code=$(curl --interface "$iface" -4 -s -o /dev/null -w '%{http_code}' --connect-timeout 2.5 --max-time 4 "https://www.youtube.com/generate_204" 2>/dev/null || true)
  if ! warp_http_ok "${yt_code:-000}"; then
    yt_code=$(curl --interface "$iface" -4 -s -o /dev/null -w '%{http_code}' --connect-timeout 2.5 --max-time 4 "https://www.youtube.com/generate_204" 2>/dev/null || true)
  fi
  if ! warp_http_ok "${yt_code:-000}"; then
    # Never drop a foreign 4/4 Telegram session solely because YouTube generate_204 hiccupped.
    if ! warp_is_rf_colo "$colo" && [ "$dc_ok" -ge 4 ]; then
      yt_code="${yt_code:-000}(tg-ok)"
    else
      WARP_EGRESS_DETAIL="colo=${colo:-?},t.me=${tme_code},yt=${yt_code:-000}"
      return 1
    fi
  fi

  # Sustained throughput check: keep healthy ARN 4/4 stable down to 350KB/s while catching
  # sluggish AMS/LHR routes (<450-650KB/s) that degrade responsiveness.
  local sp_bytes=262144 sp_tout=3.5 min_bps="${WARP_MIN_BPS_WATCH:-450000}"
  if [ "$mode" = "strict" ]; then
    sp_bytes=524288
    sp_tout=4
    min_bps="${WARP_MIN_BPS_STRICT:-900000}"
    if warp_is_rf_colo "$colo"; then
      [ "$allow_dme" = "1" ] && min_bps=1500000 || min_bps=2500000
    fi
  elif warp_is_rf_colo "$colo"; then
    min_bps=800000
  elif [ "$colo" = "LHR" ]; then
    min_bps=650000
  elif [ "$colo" = "ARN" ] && [ "$dc_ok" -ge 4 ]; then
    min_bps=350000
  fi
  local sp_res sp_code sp_size sp_bps sp_time
  sp_res=$(curl --interface "$iface" -4 -sS -o /dev/null \
    -w '%{http_code} %{size_download} %{speed_download} %{time_total}' \
    --connect-timeout 2 --max-time "$sp_tout" "https://speed.cloudflare.com/__down?bytes=$sp_bytes" 2>/dev/null) || sp_res="000 0 0 999"
  read -r sp_code sp_size sp_bps sp_time <<< "${sp_res:-000 0 0 999}"
  if [ "${sp_code:-000}" != "200" ] || [ "${sp_size:-0}" -lt "$sp_bytes" ] || ! awk -v b="${sp_bps:-0}" -v m="$min_bps" 'BEGIN{exit !(b + 0 >= m + 0)}'; then
    WARP_EGRESS_DETAIL="colo=${colo:-?},t.me=${tme_code}/${tme_time}s,yt=${yt_code},spd=${sp_bps:-0}Bps/${sp_size:-0}B"
    return 1
  fi

  local sp_mb
  sp_mb=$(awk -v b="${sp_bps:-0}" 'BEGIN{printf "%.2f", b/1048576}')
  WARP_EGRESS_DETAIL="colo=${colo:-?},${tme_lbl}=${tme_code}/${tme_time}s,yt=${yt_code},dc=${dc_ok}/4,${sp_mb}MB/s"
  return 0
}
EOF
  chmod +x "$USQUE_DIR/egress.sh"

  cat > /usr/local/bin/warp-run.sh <<'RUNEOF'
#!/bin/bash
# IPv4-only usque runner: exits cleanly on TUN drops or silent reconnect drift so systemd restarts cleanly.
set -u
STATE=/etc/usque/transport
STAMP=/run/warp-transport.last
END_FILE=/etc/usque/endpoint
PORT_FILE=/etc/usque/port
SNI_FILE=/etc/usque/sni
EP_FAIL=/run/warp-endpoint.fail
FAIL_COUNT_FILE=/run/warp-fail-count
EGRESS_TRIES_FILE=/run/warp-egress-tries
LOG=/var/log/warp-watch.log
IFACE=warp
SNI=consumer-masque.cloudflareclient.com
H2_SNI="${WARP_SNI:-vk.com}"
H2_SNI_WHITELIST="${WARP_SNI_WHITELIST:-vk.com ozon.ru gosuslugi.ru mail.ru}"
# .198.* verified primary pool; .199.* kept at tail as secondary fallback.
EP_POOL_PRIMARY="${WARP_EP_POOL:-${WARP_H2_POOL:-162.159.198.23 162.159.198.42 162.159.198.49 162.159.198.31 162.159.198.13 162.159.198.22 162.159.198.9 162.159.198.3 162.159.198.5 162.159.198.6 162.159.198.7 162.159.198.8 162.159.198.10 162.159.198.11 162.159.198.12 162.159.198.20 162.159.198.50 162.159.198.58 162.159.198.71 162.159.198.84 162.159.198.96 162.159.198.105 162.159.198.119 162.159.198.134 162.159.198.148 162.159.198.150 162.159.198.163 162.159.198.180 162.159.198.200 162.159.198.215 162.159.198.243 162.159.198.246 162.159.198.248 162.159.198.249 162.159.198.250 162.159.198.252 162.159.198.254}}"
EP_POOL_SECONDARY="162.159.199.3 162.159.199.5 162.159.199.10 162.159.199.23 162.159.199.31 162.159.199.42"
EP_POOL="$EP_POOL_PRIMARY $EP_POOL_SECONDARY"
GRACE="${WARP_TRANSPORT_GRACE:-14}"
COOLDOWN="${WARP_TRANSPORT_COOLDOWN:-300}"
EP_COOLDOWN="${WARP_ENDPOINT_COOLDOWN:-300}"
TLS_CACHE=/run/warp-tls.ok
TRANSPORT_FAILS_FILE=/run/warp-transport-fails
MAX_EP_TRIES="${WARP_MAX_EP_TRIES:-8}"
MAX_FOREIGN_TRIES="${WARP_MAX_FOREIGN_TRIES:-28}"
MAX_EGRESS_TRIES="${WARP_MAX_EGRESS_TRIES:-32}"

[ -f /etc/usque/warp.env ] && . /etc/usque/warp.env 2>/dev/null || true
[ -f /etc/usque/egress.sh ] && . /etc/usque/egress.sh

transport=$(tr -d '[:space:]' < "$STATE" 2>/dev/null || true)
[ "$transport" = quic ] || transport=http2

log() { echo "$(date '+%F %T') [transport] $*" >> "$LOG"; }

cfg_get() { sed -n 's/.*"'"$1"'"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' /etc/usque/config.json 2>/dev/null | head -1; }
cfg_set() {
  if grep -q "\"$1\"" /etc/usque/config.json 2>/dev/null; then
    sed -i -E 's/("'"$1"'"[[:space:]]*:[[:space:]]*")[^"]*"/\1'"$2"'"/' /etc/usque/config.json 2>/dev/null || true
  fi
}

pick_sni_for_port() {
  # Always stick to zapret-whitelisted SNIs so nfqws never injects fake DPI desync packets into MASQUE TLS.
  printf '%s\n' $H2_SNI_WHITELIST | awk 'NF' | shuf -n 1 || echo "$H2_SNI"
}

tls_ok() {
  local ip="$1" probe_port="${2:-443}" probe_sni="$SNI" now cached
  [ "$transport" = http2 ] && probe_sni="${3:-$H2_SNI}"
  now=$(date +%s)
  cached=$(awk -v k="${ip}:${probe_port}" '$1==k{print $2}' "$TLS_CACHE" 2>/dev/null | tail -1)
  case "$cached" in ''|*[!0-9]*) cached=0;; esac
  if [ $((now - cached)) -lt 1800 ]; then
    return 0
  fi
  if timeout 1.5 openssl s_client -connect "$ip:$probe_port" -servername "$probe_sni" </dev/null 2>/dev/null \
    | openssl x509 -noout -subject 2>/dev/null | grep -q 'masque\.cloudflareclient\.com'; then
    awk -v k="${ip}:${probe_port}" -v now="$now" '$1!=k && $2+0 >= now-1800' "$TLS_CACHE" 2>/dev/null > "$TLS_CACHE.tmp" || true
    printf '%s %s\n' "${ip}:${probe_port}" "$now" >> "$TLS_CACHE.tmp"
    mv -f "$TLS_CACHE.tmp" "$TLS_CACHE" 2>/dev/null || true
    return 0
  fi
  return 1
}

endpoint_usable() {
  local ip="$1" port="${2:-443}" sni="${3:-$H2_SNI}" ts now
  now=$(date +%s)
  ts=$(awk -v ip="$ip" '$1==ip{print $2}' "$EP_FAIL" 2>/dev/null | tail -1)
  case "$ts" in ''|*[!0-9]*) ts=0;; esac
  [ $((now - ts)) -ge "$EP_COOLDOWN" ] || return 1
  tls_ok "$ip" "$port" "$sni"
}

pick_port_for_ep() {
  local ip="$1" prev_port="${2:-443}" next_port next_sni
  if [ "$transport" != http2 ]; then
    echo "443 $SNI"; return 0
  fi
  case "$prev_port" in
    500)  next_port=8443 ;;
    8443) next_port=443 ;;
    *)    next_port=500 ;;
  esac
  next_sni=$(pick_sni_for_port "$next_port")
  if tls_ok "$ip" "$next_port" "$next_sni"; then
    echo "$next_port $next_sni"; return 0
  fi
  echo "500 $(pick_sni_for_port 500)"
}

shuffled_pool() {
  { printf '%s\n' $EP_POOL_PRIMARY | awk 'NF' | shuf; printf '%s\n' $EP_POOL_SECONDARY | awk 'NF' | shuf; } 2>/dev/null || printf '%s\n' $EP_POOL
}

pick_endpoint() {
  local skip="$1" ip sni443
  sni443=$(pick_sni_for_port 443)
  while IFS= read -r ip; do
    [ -n "$ip" ] && [ "$ip" != "$skip" ] || continue
    if endpoint_usable "$ip" 443 "$sni443"; then echo "$ip"; return 0; fi
  done < <(shuffled_pool)
  return 1
}

# Round-robin across shuffled IPs without poisoning EP_FAIL on a Russian Anycast ECMP roll.
pick_next_endpoint() {
  local cur="$1" cand="" ip
  cand=$(pick_endpoint "$cur" || true)
  if [ -n "$cand" ]; then
    echo "$cand"
    return 0
  fi
  for ip in $EP_POOL; do
    [ -n "$ip" ] && [ "$ip" != "$cur" ] && echo "$ip" && return 0
  done
  echo "$cur"
}

mark_ep_fail() {
  local bad="$1" now="$2"
  [ -n "$bad" ] || return 0
  awk -v now="$now" -v ttl="$EP_COOLDOWN" '$2 + 0 >= now - ttl' "$EP_FAIL" 2>/dev/null > "$EP_FAIL.tmp" || true
  printf '%s %s\n' "$bad" "$now" >> "$EP_FAIL.tmp"
  mv -f "$EP_FAIL.tmp" "$EP_FAIL" 2>/dev/null || true
}

set_active_endpoint() {
  local next_ip="$1" next_port="$2" next_sni="$3"
  cfg_set endpoint_h2_v4 "$next_ip"
  cfg_set endpoint_v4 "$next_ip"
  echo "$next_ip" > "$END_FILE"
  echo "$next_port" > "$PORT_FILE"
  echo "$next_sni" > "$SNI_FILE"
}

rotate_on_failure() {
  local cur_ep="$1" now last next t_fails next_sni
  touch /run/warp-rotated
  now=$(date +%s)
  last=$(cat "$STAMP" 2>/dev/null || echo 0)
  case "$last" in ''|*[!0-9]*) last=0;; esac
  t_fails=$(cat "$TRANSPORT_FAILS_FILE" 2>/dev/null || echo 0)
  case "$t_fails" in ''|*[!0-9]*) t_fails=0;; esac
  t_fails=$((t_fails + 1))
  echo "$t_fails" > "$TRANSPORT_FAILS_FILE"

  mark_ep_fail "$cur_ep" "$now"
  next=$(pick_endpoint "$cur_ep" || true)
  next_sni=$(pick_sni_for_port 500)
  if [ "$transport" = quic ]; then
    # Never linger on UDP/QUIC when blocked by TSPU: fall straight back to HTTP/2.
    rm -f "$EP_FAIL"
    echo 0 > "$TRANSPORT_FAILS_FILE"
    echo http2 > "$STATE"
    echo "$now" > "$STAMP"
    transport=http2
    [ -n "$next" ] && set_active_endpoint "$next" 500 "$next_sni"
    log "quic failed - reverting immediately to http2 (${next:-$cur_ep}:500)"
    return 0
  fi
  if [ -n "$next" ] && [ "$t_fails" -lt "$MAX_EP_TRIES" ]; then
    set_active_endpoint "$next" 500 "$next_sni"
    log "$transport endpoint $cur_ep failed ($t_fails/$MAX_EP_TRIES) - switching to $next:500 (sni=$next_sni)"
    return 0
  fi
  if [ $((now - last)) -lt "$COOLDOWN" ]; then
    if [ -n "$next" ]; then
      set_active_endpoint "$next" 500 "$next_sni"
      log "$transport endpoint $cur_ep failed; cooldown active - trying $next:500"
      return 0
    fi
    log "$transport passes no traffic; cooldown active - waiting"
    return 0
  fi
  rm -f "$EP_FAIL"
  echo 0 > "$TRANSPORT_FAILS_FILE"
  if [ -n "$next" ]; then set_active_endpoint "$next" 500 "$next_sni"; else echo 500 > "$PORT_FILE"; echo "$next_sni" > "$SNI_FILE"; fi
  echo quic > "$STATE"
  echo "$now" > "$STAMP"
  log "$transport passes no traffic - probing quic"
}

ensure_breakout_route() {
  local target_ip="$1" gw
  gw=$(ip -4 route show default | awk '/default/{print $3; exit}')
  if [ -n "$gw" ] && [ -n "$target_ip" ]; then
    ip route replace "$target_ip"/32 via "$gw" 2>/dev/null || return 0
    grep -qxF "$target_ip" /run/warp-breakout-ips 2>/dev/null || echo "$target_ip" >> /run/warp-breakout-ips
  fi
}

usque_pid=""
monitor_pid=""
log_pid=""
log_fifo=/run/warp-usque.fifo
stopping=0
cleanup_child() {
  [ -n "$monitor_pid" ] && kill "$monitor_pid" 2>/dev/null || true
  if [ -n "$usque_pid" ]; then
    kill "$usque_pid" 2>/dev/null || true
    wait "$usque_pid" 2>/dev/null || true
  fi
  [ -n "$monitor_pid" ] && wait "$monitor_pid" 2>/dev/null || true
  [ -n "$log_pid" ] && wait "$log_pid" 2>/dev/null || true
  usque_pid=""
  monitor_pid=""
  log_pid=""
  rm -f "$log_fifo" /run/warp-usque.pid /run/warp-healthy /run/warp-egress-ok
}
trap 'stopping=1; cleanup_child; exit 0' TERM INT

rc=0
while [ "$stopping" -eq 0 ]; do
  transport=$(tr -d '[:space:]' < "$STATE" 2>/dev/null || true)
  [ "$transport" = quic ] || transport=http2
  if [ "$transport" = http2 ]; then cfg_key=endpoint_h2_v4; else cfg_key=endpoint_v4; fi
  cur=$(cfg_get "$cfg_key")
  ep_port=$(tr -d '[:space:]' < "$PORT_FILE" 2>/dev/null || echo 443)
  case "$ep_port" in 443|500|8443) ;; *) ep_port=443;; esac
  ep_sni=$(tr -d '[:space:]' < "$SNI_FILE" 2>/dev/null || echo "$H2_SNI")
  case " $H2_SNI_WHITELIST " in *" $ep_sni "*) ;; *) ep_sni=$(pick_sni_for_port "$ep_port");; esac

  if [ -n "$cur" ] && case " $EP_POOL " in *" $cur "*) true;; *) false;; esac && endpoint_usable "$cur" "$ep_port" "$ep_sni"; then
    ep="$cur"
  else
    ep=$(pick_endpoint "" || true)
    ep_port=500
    ep_sni=$(pick_sni_for_port 500)
  fi
  if [ -n "$ep" ]; then
    set_active_endpoint "$ep" "$ep_port" "$ep_sni"
    ensure_breakout_route "$ep"
    log "$transport endpoint $ep:$ep_port sni=$ep_sni (IPv4 TLS ok)"
  fi

  args=(nativetun -c /etc/usque/config.json -n "$IFACE"
        --always-reconnect --no-tunnel-ipv6
        --keepalive-period 8s --on-connect /etc/usque/up.sh)
  [ "$transport" = http2 ] && args+=(--http2 -s "$ep_sni" -P "$ep_port")

  rm -f /run/warp-healthy /run/warp-egress-ok /run/warp-rotated /run/warp-reroll-fast /run/warp-usque.pid /run/warp-session.start "$log_fifo"
  mkfifo "$log_fifo"
  # Disable Go PQ X25519MLKEM768 so ClientHello stays single-packet (<400B) and
  # does not trigger DPI/TSPU TCP-443 blackholing after ~3 KB.
  GODEBUG="tlsmlkem=0,tlskyber=0" /usr/local/bin/usque "${args[@]}" >"$log_fifo" 2>&1 &
  usque_pid=$!
  echo "$usque_pid" > /run/warp-usque.pid

  (
    seen_connect=0
    last_recheck=0
    while IFS= read -r line; do
      printf '%s\n' "$line" >&2
      case "$line" in
        *"not pollable"*)
          pid=$(cat /run/warp-usque.pid 2>/dev/null || true)
          [ -n "$pid" ] && kill "$pid" 2>/dev/null || true
          ;;
        *"Connected to MASQUE server"*)
          seen_connect=$((seen_connect + 1))
          if [ "$seen_connect" -gt 1 ]; then
            now=$(date +%s)
            if [ $((now - last_recheck)) -ge 15 ]; then
              last_recheck="$now"
              (
                sleep 2
                pid=$(cat /run/warp-usque.pid 2>/dev/null || true)
                [ -n "$pid" ] && kill -0 "$pid" 2>/dev/null || exit 0
                [ -f /run/warp-rotated ] && exit 0
                if ! WARP_ALLOW_DME=0 WARP_MIN_DC_OK=3 warp_egress_check watch; then
                  next=$(pick_next_endpoint "$ep")
                  read -r next_port next_sni < <(pick_port_for_ep "$next" "$ep_port")
                  set_active_endpoint "$next" "$next_port" "$next_sni"
                  touch /run/warp-rotated /run/warp-reroll-fast
                  rm -f /run/warp-healthy /run/warp-egress-ok
                  log "silent reconnect drifted ($WARP_EGRESS_DETAIL) - rerolling to $next:$next_port sni=$next_sni"
                  kill "$pid" 2>/dev/null || true
                else
                  log "silent reconnect verified healthy ($WARP_EGRESS_DETAIL)"
                fi
              ) </dev/null >/dev/null 2>&1 &
            fi
          fi
          ;;
      esac
    done < "$log_fifo"
  ) &
  log_pid=$!

  (
    # Wall-clock readiness deadline + early bailout on MASQUE dead-trace keeps ECMP hunting crisp.
    grace_deadline=$(( $(date +%s) + GRACE ))
    no_trace_streak=0
    while [ "$(date +%s)" -lt "$grace_deadline" ]; do
      kill -0 "$usque_pid" 2>/dev/null || exit 0
      if [ -e "/sys/class/net/$IFACE" ] && ip route show table 10000 2>/dev/null | grep -q default; then
        tr=$(curl --interface "$IFACE" -4 -s --connect-timeout 1 --max-time 1.2 https://1.1.1.1/cdn-cgi/trace 2>/dev/null || true)
        colo=$(printf '%s\n' "$tr" | awk -F= '/^colo=/{print $2; exit}' | tr -d '\r\n ')
        if [ -n "$colo" ]; then
          no_trace_streak=0
          etries=$(cat "$EGRESS_TRIES_FILE" 2>/dev/null || echo 0)
          case "$etries" in ''|*[!0-9]*) etries=0;; esac
          allow_dme=0
          min_dc_ok=4
          skip_lhr=0
          skip_ams=0
          min_bps_strict=900000
          [ "$etries" -ge 18 ] && min_dc_ok=2
          [ "$etries" -lt 6 ] && skip_ams=1
          [ "$etries" -lt 18 ] && skip_lhr=1
          [ "$etries" -ge 16 ] && min_bps_strict=450000
          [ "$etries" -ge "$MAX_FOREIGN_TRIES" ] && allow_dme=1
          if [ "$allow_dme" -eq 0 ] && { warp_is_rf_colo "$colo" || { [ "$skip_lhr" -eq 1 ] && [ "$colo" = "LHR" ]; } || { [ "$skip_ams" -eq 1 ] && [ "$colo" = "AMS" ]; }; } && [ "$etries" -lt "$MAX_EGRESS_TRIES" ]; then
            etries=$((etries + 1))
            echo "$etries" > "$EGRESS_TRIES_FILE"
            echo 0 > "$FAIL_COUNT_FILE"
            echo 0 > "$TRANSPORT_FAILS_FILE"
            next=$(pick_next_endpoint "$ep")
            read -r next_port next_sni < <(pick_port_for_ep "$next" "$ep_port")
            set_active_endpoint "$next" "$next_port" "$next_sni"
            touch /run/warp-rotated /run/warp-reroll-fast
            log "$transport endpoint $ep:$ep_port sni=$ep_sni colo=$colo (PoP skip) - fast reroll ($etries/$MAX_EGRESS_TRIES) -> $next:$next_port sni=$next_sni"
            kill "$usque_pid" 2>/dev/null || true
            exit 0
          fi
          if WARP_ALLOW_DME="$allow_dme" WARP_MIN_DC_OK="$min_dc_ok" WARP_SKIP_LHR="$skip_lhr" WARP_SKIP_AMS="$skip_ams" WARP_MIN_BPS_STRICT="$min_bps_strict" warp_egress_check strict; then
            echo 0 > "$FAIL_COUNT_FILE"
            echo 0 > "$TRANSPORT_FAILS_FILE"
            echo 0 > "$EGRESS_TRIES_FILE"
            case "$WARP_EGRESS_DETAIL" in
              *"dc=4/4"*) rm -f /run/warp-no-dc4 2>/dev/null || true ;;
              *) date +%s > /run/warp-no-dc4 2>/dev/null || true ;;
            esac
            touch /run/warp-healthy /run/warp-egress-ok
            date +%s > /run/warp-session.start 2>/dev/null || true
            log "$transport endpoint $ep:$ep_port sni=$ep_sni egress OK ($WARP_EGRESS_DETAIL)"
            exit 0
          fi
          if [ "$etries" -lt "$MAX_EGRESS_TRIES" ]; then
            etries=$((etries + 1))
            echo "$etries" > "$EGRESS_TRIES_FILE"
            echo 0 > "$FAIL_COUNT_FILE"
            echo 0 > "$TRANSPORT_FAILS_FILE"
            next=$(pick_next_endpoint "$ep")
            read -r next_port next_sni < <(pick_port_for_ep "$next" "$ep_port")
            set_active_endpoint "$next" "$next_port" "$next_sni"
            touch /run/warp-rotated /run/warp-reroll-fast
            log "$transport endpoint $ep:$ep_port sni=$ep_sni degraded ($WARP_EGRESS_DETAIL) - rerolling ($etries/$MAX_EGRESS_TRIES) -> $next:$next_port sni=$next_sni"
            kill "$usque_pid" 2>/dev/null || true
            exit 0
          fi
          log "egress still degraded after $MAX_EGRESS_TRIES tries ($WARP_EGRESS_DETAIL); keeping working $transport tunnel on $ep:$ep_port"
          echo 0 > "$FAIL_COUNT_FILE"
          echo 0 > "$TRANSPORT_FAILS_FILE"
          echo 0 > "$EGRESS_TRIES_FILE"
          touch /run/warp-healthy
          date +%s > /run/warp-session.start 2>/dev/null || true
          exit 0
        else
          no_trace_streak=$((no_trace_streak + 1))
          if [ "$no_trace_streak" -ge 3 ]; then
            log "$transport endpoint $ep:$ep_port sni=$ep_sni MASQUE up but trace empty ($no_trace_streak/3) - fast reroll"
            break
          fi
        fi
      fi
      sleep 0.15
    done
    kill -0 "$usque_pid" 2>/dev/null || exit 0
    echo 0 > "$FAIL_COUNT_FILE"
    echo 0 > "$EGRESS_TRIES_FILE"
    rotate_on_failure "$ep"
    touch /run/warp-reroll-fast
    kill "$usque_pid" 2>/dev/null || true
  ) &
  monitor_pid=$!

  set +e
  wait "$usque_pid"
  rc=$?
  set -e
  kill "$monitor_pid" 2>/dev/null || true
  wait "$monitor_pid" 2>/dev/null || true
  wait "$log_pid" 2>/dev/null || true
  usque_pid=""
  monitor_pid=""
  log_pid=""
  rm -f "$log_fifo" /run/warp-usque.pid

  if [ "$stopping" -eq 1 ]; then
    rm -f /run/warp-healthy /run/warp-rotated /run/warp-reroll-fast
    exit 0
  fi

  if [ -f /run/warp-reroll-fast ]; then
    rm -f /run/warp-healthy /run/warp-egress-ok /run/warp-rotated /run/warp-reroll-fast
    ip link set dev "$IFACE" down 2>/dev/null || true
    ip link del dev "$IFACE" 2>/dev/null || true
    continue
  fi

  if [ ! -f /run/warp-healthy ] && [ ! -f /run/warp-rotated ]; then
    echo 0 > "$EGRESS_TRIES_FILE"
    fails=$(cat "$FAIL_COUNT_FILE" 2>/dev/null || echo 0)
    case "$fails" in ''|*[!0-9]*) fails=0;; esac
    fails=$((fails + 1))
    echo "$fails" > "$FAIL_COUNT_FILE"
    if [ "$fails" -ge 2 ]; then
      rotate_on_failure "$ep"
      echo 0 > "$FAIL_COUNT_FILE"
    else
      next=$(pick_next_endpoint "$ep")
      read -r next_port next_sni < <(pick_port_for_ep "$next" "$ep_port")
      set_active_endpoint "$next" "$next_port" "$next_sni"
    fi
    rm -f /run/warp-healthy /run/warp-rotated
    ip link set dev "$IFACE" down 2>/dev/null || true
    ip link del dev "$IFACE" 2>/dev/null || true
    continue
  fi
  rm -f /run/warp-healthy /run/warp-rotated
  break
done
exit "$rc"
RUNEOF
  chmod +x /usr/local/bin/warp-run.sh
  [ -f /etc/usque/transport ] || echo http2 > /etc/usque/transport

  cat > /etc/systemd/system/usque.service <<EOF
[Unit]
Description=Cloudflare WARP via usque (IPv4 MASQUE)
After=network-online.target
Wants=network-online.target
StartLimitIntervalSec=0

[Service]
Type=simple
ExecStartPre=/bin/sh -c '/etc/usque/down.sh 2>/dev/null || ip link del dev warp 2>/dev/null || true'
ExecStart=/usr/local/bin/warp-run.sh
ExecStopPost=/bin/sh -c '/etc/usque/down.sh 2>/dev/null || ip link del dev warp 2>/dev/null || true'
Restart=always
RestartSec=1
TimeoutStopSec=5
LimitNOFILE=65535

[Install]
WantedBy=multi-user.target
EOF

  systemctl daemon-reload
}

install_preflight_script() {
  cat > /usr/local/bin/warp-preflight.sh <<'PFEOF'
#!/bin/bash
# Make-before-break background preflight: probes shuffled (endpoint, port, sni) candidates over
# temporary loopback usque socks while live nativetun stays uninterrupted.
set -u
[ -f /etc/usque/warp.env ] && . /etc/usque/warp.env 2>/dev/null || true
[ -f /etc/usque/egress.sh ] && . /etc/usque/egress.sh || exit 1

USQUE_BIN=/usr/local/bin/usque
USQUE_CONF=/etc/usque/config.json
LOG=/var/log/warp-watch.log
PF_PORT="${WARP_PF_PORT:-19089}"
H2_SNI_WHITELIST="${WARP_SNI_WHITELIST:-vk.com ozon.ru gosuslugi.ru mail.ru}"
EP_POOL_PRIMARY="${WARP_EP_POOL:-${WARP_H2_POOL:-162.159.198.23 162.159.198.42 162.159.198.49 162.159.198.31 162.159.198.13 162.159.198.22 162.159.198.9 162.159.198.3 162.159.198.5 162.159.198.6 162.159.198.7 162.159.198.8 162.159.198.10 162.159.198.11 162.159.198.12 162.159.198.20 162.159.198.50 162.159.198.58 162.159.198.71 162.159.198.84 162.159.198.96 162.159.198.105 162.159.198.119 162.159.198.134 162.159.198.148 162.159.198.150 162.159.198.163 162.159.198.180 162.159.198.200 162.159.198.215 162.159.198.243 162.159.198.246 162.159.198.248 162.159.198.249 162.159.198.250 162.159.198.252 162.159.198.254}}"
MAX_PROBES="${WARP_PF_MAX:-4}"

[ -s "$USQUE_CONF" ] || exit 1
exec 7>/run/warp-preflight.lock
flock -n 7 || exit 1

log() { echo "$(date '+%F %T') [preflight] $*" >> "$LOG"; }

cur_ep=$(sed -n 's/.*"endpoint_h2_v4"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' "$USQUE_CONF" 2>/dev/null | head -1)
mapfile -t cands < <(printf '%s\n' $EP_POOL_PRIMARY | awk 'NF' | shuf | head -n "$MAX_PROBES")
snis_safe=($H2_SNI_WHITELIST)

tmp_cfg=$(mktemp /tmp/warp-pf-cfg.XXXXXX)
tmp_log=$(mktemp /tmp/warp-pf-log.XXXXXX)
pf_pid=""
cleanup() {
  [ -n "$pf_pid" ] && kill "$pf_pid" 2>/dev/null || true
  [ -n "$pf_pid" ] && wait "$pf_pid" 2>/dev/null || true
  rm -f "$tmp_cfg" "$tmp_log" /run/warp-preflight.lock
}
trap cleanup EXIT

best_fb=""
i=0
for ip in "${cands[@]}"; do
  [ "$ip" = "$cur_ep" ] && [ "${#cands[@]}" -gt 1 ] && continue
  i=$((i + 1))
  case $((i % 3)) in
    0) port=8443 ;;
    1) port=443 ;;
    *) port=500 ;;
  esac
  sni="${snis_safe[$((RANDOM % ${#snis_safe[@]}))]}"
  sed -E 's/("endpoint_h2_v4"[[:space:]]*:[[:space:]]*")[^"]*"/\1'"$ip"'"/; s/("endpoint_v4"[[:space:]]*:[[:space:]]*")[^"]*"/\1'"$ip"'"/' "$USQUE_CONF" > "$tmp_cfg"
  GODEBUG="tlsmlkem=0,tlskyber=0" "$USQUE_BIN" socks -c "$tmp_cfg" --http2 -P "$port" -s "$sni" -b 127.0.0.1 -p "$PF_PORT" -d 1.1.1.1 >"$tmp_log" 2>&1 &
  pf_pid=$!
  ready=0
  for _ in $(seq 1 25); do
    kill -0 "$pf_pid" 2>/dev/null || break
    if ss -ltn | grep -q ":$PF_PORT "; then ready=1; break; fi
    sleep 0.1
  done
  if [ "$ready" -eq 1 ]; then
    if warp_socks_egress_check "127.0.0.1:$PF_PORT" 0 400000; then
      log "найден чистый кандидат $ip:$port sni=$sni ($WARP_EGRESS_DETAIL) без обрыва активного туннеля"
      sed -i -E 's/("endpoint_h2_v4"[[:space:]]*:[[:space:]]*")[^"]*"/\1'"$ip"'"/; s/("endpoint_v4"[[:space:]]*:[[:space:]]*")[^"]*"/\1'"$ip"'"/' "$USQUE_CONF"
      echo "$ip" > /etc/usque/endpoint
      echo "$port" > /etc/usque/port
      echo "$sni" > /etc/usque/sni
      exit 0
    fi
    if [ -z "$best_fb" ] && warp_socks_egress_check "127.0.0.1:$PF_PORT" 1 1500000; then
      best_fb="$ip $port $sni $WARP_EGRESS_DETAIL"
    fi
  fi
  kill "$pf_pid" 2>/dev/null || true
  wait "$pf_pid" 2>/dev/null || true
  pf_pid=""
done

if [ -n "$best_fb" ]; then
  read -r ip port sni detail <<< "$best_fb"
  log "выбран быстрый fallback кандидат $ip:$port sni=$sni ($detail)"
  sed -i -E 's/("endpoint_h2_v4"[[:space:]]*:[[:space:]]*")[^"]*"/\1'"$ip"'"/; s/("endpoint_v4"[[:space:]]*:[[:space:]]*")[^"]*"/\1'"$ip"'"/' "$USQUE_CONF"
  echo "$ip" > /etc/usque/endpoint
  echo "$port" > /etc/usque/port
  echo "$sni" > /etc/usque/sni
  exit 0
fi

log "make-before-break не нашёл лучшего кандидата за $MAX_PROBES проб"
exit 1
PFEOF
  chmod +x /usr/local/bin/warp-preflight.sh
}

install_rotate_script() {
  cat > /usr/local/bin/warp-rotate.sh <<'ROTEOF'
#!/bin/bash
exec 8>/run/warp-rotate.lock
flock -n 8 || exit 0
trap 'rm -f /run/warp-rotate.lock' EXIT

USQUE_BIN=/usr/local/bin/usque
USQUE_DIR=/etc/usque
USQUE_CONF=/etc/usque/config.json
IFACE=warp
LOG=/var/log/warp-watch.log
[ -f /etc/usque/warp.env ] && . /etc/usque/warp.env
[ -f /etc/usque/egress.sh ] && . /etc/usque/egress.sh

MAX_TRY="${MAX_TRY:-3}"
MAX_LATENCY="${MAX_LATENCY:-5}"
CHECK_TARGET="${CHECK_URL:-https://api.telegram.org/}"

log() {
  if [ "${ROTATE_LOG_TO_WATCH:-1}" = "1" ]; then
    echo "$(date '+%F %T') [rotate] $*" | tee -a "$LOG"
  else
    echo "$(date '+%F %T') [rotate] $*"
  fi
}

# Rotation must not leave the tunnel down: the previous config is still valid.
fail() {
  log "$*"
  [ -s "$USQUE_CONF" ] && systemctl start usque 2>/dev/null || true
  exit 1
}

probe() {
  local res
  res=$(curl --interface "$IFACE" -4 -sS -o /dev/null --connect-timeout 2 --retry 1 \
    -w '%{http_code} %{time_total}' --max-time "$MAX_LATENCY" "$CHECK_TARGET" 2>/dev/null) || res="000 999"
  printf '%s\n' "${res:-000 999}"
}

good() {
  case "$1" in 2??|3??|401|403) ;; *) return 1;; esac
  awk -v t="$2" -v m="$MAX_LATENCY" 'BEGIN{exit !(t <= m)}' || return 1
  if declare -F warp_egress_check >/dev/null 2>&1; then
    local mdc=3 nd_ts=0
    [ -r /run/warp-no-dc4 ] && nd_ts=$(tr -d '[:space:]' < /run/warp-no-dc4 2>/dev/null || echo 0)
    case "$nd_ts" in ''|*[!0-9]*) nd_ts=0;; esac
    [ "$nd_ts" -gt 0 ] && [ $(( $(date +%s) - nd_ts )) -lt 900 ] && mdc=2
    if [ -f /run/warp-egress-ok ]; then
      WARP_ALLOW_DME=1 WARP_MIN_DC_OK="$mdc" warp_egress_check watch || return 1
    else
      WARP_ALLOW_DME=1 WARP_MIN_DC_OK="$mdc" warp_egress_check strict || return 1
    fi
  fi
  return 0
}

# Wait for warp-run.sh to finish its ECMP endpoint search before probing so
# rotate never cuts a healthy reroll short or exits on an unfiltered DME roll.
wait_runner_settled() {
  local i
  for i in $(seq 1 120); do
    [ -f /run/warp-egress-ok ] && return 0
    [ -f /run/warp-healthy ] && return 0
    sleep 0.5
  done
  return 1
}

restore_tunnel() {
  rm -f /run/warp-healthy /run/warp-egress-ok /run/warp-rotated /run/warp-reroll-fast /run/warp-egress-tries
  systemctl restart usque 2>/dev/null || true
  wait_runner_settled
}

FORCE=0
[ "${1:-}" = "--force" ] && FORCE=1

if [ "$FORCE" -eq 0 ]; then
  read -r code t < <(probe) || true
  if good "${code:-000}" "${t:-999}"; then
    log "Рабочий IP уже активен (code=$code, ${t}s, $WARP_EGRESS_DETAIL) — ротация не нужна"
    exit 0
  fi
  restore_tunnel || true
  read -r code t < <(probe) || true
  if good "${code:-000}" "${t:-999}"; then
    log "туннель восстановлен через preflight без новой регистрации (code=$code, ${t}s, $WARP_EGRESS_DETAIL)"
    exit 0
  fi
fi

API_HELPER=/usr/local/bin/warp-api-host.sh
MAX_REG_FAILS="${MAX_REG_FAILS:-2}"

# Один проход регистрации: проверенные IP из api_ips.txt, затем системный DNS.
# Каждый пин ставится в /etc/hosts только после проверки сертификата, поэтому
# заведомо чужой ответ (например, перехват провайдера) больше не попадает в hosts.
try_register() {
  local try_ip
  local -a ips=()
  if [ -s "$USQUE_DIR/api_ips.txt" ]; then
    mapfile -t ips < "$USQUE_DIR/api_ips.txt"
  fi
  for try_ip in "${ips[@]}" ""; do
    if [ -n "$try_ip" ]; then
      [ -x "$API_HELPER" ] && "$API_HELPER" pin "$try_ip" >/dev/null 2>&1 || true
    else
      [ -x "$API_HELPER" ] && "$API_HELPER" clear >/dev/null 2>&1 || true
    fi
    rm -f "$USQUE_DIR/config.json.tmp" 2>/dev/null || true
    out=$(GODEBUG="tlsmlkem=0,tlskyber=0" $USQUE_BIN register -a -c "$USQUE_DIR/config.json.tmp" 2>&1 || true)
    if [ -s "$USQUE_DIR/config.json.tmp" ]; then
      mv -f "$USQUE_DIR/config.json.tmp" "$USQUE_CONF"
      if [ -n "$try_ip" ]; then
        { printf '%s\n' "$try_ip"; grep -vxF "$try_ip" "$USQUE_DIR/api_ips.txt" 2>/dev/null || true; } \
          > "$USQUE_DIR/api_ips.txt.tmp" && mv -f "$USQUE_DIR/api_ips.txt.tmp" "$USQUE_DIR/api_ips.txt"
      fi
      log "регистрация успешна (${try_ip:-системный DNS})"
      return 0
    fi
    short_err="$(echo "$out" | grep -iE 'timeout|failed to register|refused|certificate|error' | tail -1)"
    [ -z "$short_err" ] && short_err="$(echo "$out" | tail -1)"
    log "регистрация (${try_ip:-системный DNS}) не удалась ($short_err)"
    # Cloudflare принял запрос и отказал (rate limit / 1015). Перебор остальных
    # IP не поможет и только продлит бан — выходим сразу.
    if echo "$out" | grep -qiE '1015|rate.?limit|too many requests|parse error response'; then
      return 2
    fi
  done
  return 1
}

attempt=0
reg_fails=0
while [ "$attempt" -lt "$MAX_TRY" ]; do
  attempt=$((attempt + 1))
  log "попытка $attempt/$MAX_TRY: подбор рабочего IP"

  # Список из api_ips.txt мог устареть: перед каждой попыткой перепроверяем.
  if [ -x "$API_HELPER" ]; then
    "$API_HELPER" probe >/dev/null 2>&1 || true
  fi
  try_register
  rc=$?
  if [ "$rc" -ne 0 ]; then
    reg_fails=$((reg_fails + 1))
    [ -x "$API_HELPER" ] && "$API_HELPER" clear >/dev/null 2>&1 || true
    if [ "$rc" -eq 2 ]; then
      date +%s > /run/warp-ratelimit 2>/dev/null || true
      fail "Cloudflare временно ограничил регистрацию — повторите смену IP через несколько минут"
    fi
    if [ "$reg_fails" -ge "$MAX_REG_FAILS" ]; then
      fail "регистрация не удалась $reg_fails раз(а) подряд — Cloudflare API недоступен, дальше не пробую"
    fi
    sleep 3
    continue
  fi
  reg_fails=0
  rm -f /run/warp-ratelimit /run/warp-healthy /run/warp-egress-ok /run/warp-rotated /run/warp-egress-tries 2>/dev/null || true
  systemctl restart usque

  wait_runner_settled || true
  if [ ! -f /run/warp-egress-ok ]; then
    rm -f /run/warp-healthy /run/warp-egress-ok /run/warp-rotated /run/warp-egress-tries
    systemctl restart usque 2>/dev/null || true
    wait_runner_settled || true
  fi

  read -r code t < <(probe) || true
  if good "${code:-000}" "${t:-999}"; then
    new_ip="$(curl --interface "$IFACE" -4 -s --max-time 5 https://api.ipify.org 2>/dev/null || true)"
    if ! [[ "$new_ip" =~ ^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
      new_ip="$(curl --interface "$IFACE" -s --max-time 5 https://1.1.1.1/cdn-cgi/trace 2>/dev/null | awk -F= '/ip=/{print $2}' || true)"
    fi
    new_ip="$(echo "$new_ip" | tr -d '\r\n ')"
    if ! [[ "$new_ip" =~ ^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+$ ]]; then new_ip="unknown"; fi
    log "успех: рабочий IP $new_ip (попытка $attempt, code=$code, ${t}s, $WARP_EGRESS_DETAIL)"
    exit 0
  fi
  log "IP/выход не прошёл проверку (code=${code:-000}, ${t}s, ${WARP_EGRESS_DETAIL:-unknown}, лимит ${MAX_LATENCY}s)"
done
fail "не удалось подобрать рабочий IP за $MAX_TRY попыток"
ROTEOF
  chmod +x /usr/local/bin/warp-rotate.sh
}

install_watch_cron() {
  [ -f /etc/usque/warp.env ] && . /etc/usque/warp.env
  CHECK_INTERVAL="${CHECK_INTERVAL:-2}"
  cat > /usr/local/bin/warp-watch.sh <<'WATCHEOF'
#!/bin/bash
# Сторож WARP-туннеля (usque) с быстрым 3s-подтверждением и make-before-break восстановлением.
[ -f /etc/usque/warp.env ] && . /etc/usque/warp.env
[ -f /etc/usque/egress.sh ] && . /etc/usque/egress.sh
IFACE=warp
LOG=/var/log/warp-watch.log
STATE=/run/warp-watch.state
NEUTRAL=https://1.1.1.1/
TABLE=10000
CHECK_TARGET="${CHECK_URL:-https://api.telegram.org/}"
MAX_LATENCY="${MAX_LATENCY:-5}"
AUTO_ROTATE="${AUTO_ROTATE:-1}"

exec 9>/run/warp-watch.lock
flock -n 9 || exit 0

# Не запускаться во время установки, ротации или активного старта/перебора usque.
if [ -f /run/warp-install.lock ] || [ -f /run/warp-rotate.lock ] || pgrep -f "warp-rotate.sh" >/dev/null 2>&1; then
  exit 0
fi

# Если сервис остановлен пользователем — не перезапускать
if ! systemctl is-active --quiet usque 2>/dev/null; then
  exit 0
fi

if [ ! -f /run/warp-healthy ] && [ -s /run/warp-usque.pid ]; then
  exit 0
fi

log() { echo "$(date '+%F %T') $*" >> "$LOG"; }

if [ -f "$LOG" ] && [ "$(wc -c < "$LOG")" -gt 2097152 ]; then
  tail -n 1500 "$LOG" > "$LOG.tmp" && mv -f "$LOG.tmp" "$LOG"
fi

get_code() {
  curl --interface "$IFACE" -4 -sS -o /dev/null -w '%{http_code}' --max-time "${2:-10}" "$1" 2>/dev/null || true
}
probe_target() {
  local res
  res=$(curl --interface "$IFACE" -4 -sS -o /dev/null -w '%{http_code} %{time_total}' \
    --max-time "$((MAX_LATENCY + 2))" "$CHECK_TARGET" 2>/dev/null) || res="000 999"
  printf '%s\n' "${res:-000 999}"
}
is_ok() { case "$1" in 2??|3??|401|403) return 0;; *) return 1;; esac; }
is_fast() { awk -v t="$1" -v m="$MAX_LATENCY" 'BEGIN{exit !(t <= m)}'; }
egress_ok() {
  egress_detail="ok"
  if declare -F warp_egress_check >/dev/null 2>&1; then
    local mdc="${WARP_MIN_DC_OK:-3}" nd_ts=0
    [ -r /run/warp-no-dc4 ] && nd_ts=$(tr -d '[:space:]' < /run/warp-no-dc4 2>/dev/null || echo 0)
    case "$nd_ts" in ''|*[!0-9]*) nd_ts=0;; esac
    [ "$nd_ts" -gt 0 ] && [ $(( $(date +%s) - nd_ts )) -lt 900 ] && mdc=2
    WARP_MIN_DC_OK="$mdc" warp_egress_check watch
    local rc=$?
    egress_detail="$WARP_EGRESS_DETAIL"
    return $rc
  fi
  return 0
}

wait_runner_settled() {
  local i
  for i in $(seq 1 120); do
    [ -f /run/warp-egress-ok ] && return 0
    [ -f /run/warp-healthy ] && return 0
    sleep 0.5
  done
  return 1
}

# Cloudflare rate-limits registrations; rotating inside the window only extends
# the ban, and warp-run.sh can try the other transport meanwhile.
rotate_now() {
  local stamp age
  stamp=$(cat /run/warp-ratelimit 2>/dev/null || echo 0)
  case "$stamp" in ''|*[!0-9]*) stamp=0;; esac
  age=$(( $(date +%s) - stamp ))
  if [ "$stamp" -gt 0 ] && [ "$age" -lt 1800 ]; then
    log "смена IP на паузе: Cloudflare ограничил регистрацию ${age}s назад"
    return 0
  fi
  [ -x /usr/local/bin/warp-rotate.sh ] && bash /usr/local/bin/warp-rotate.sh >/dev/null 2>&1
}

run_full_probe() {
  neutral=$(get_code "$NEUTRAL" 4)
  read -r code t < <(probe_target) || true
  if ! is_ok "$neutral"; then
    local n2
    n2=$(get_code https://www.youtube.com/generate_204 4)
    if is_ok "$n2"; then
      neutral="$n2"
    elif is_ok "$code"; then
      neutral="$code"
    fi
  fi
  egress_detail="ok"
  egress_passed=1
  if is_ok "$neutral" && is_ok "$code" && is_fast "$t"; then
    egress_ok || egress_passed=0
  fi
  is_ok "$neutral" && is_ok "$code" && is_fast "$t" && [ "$egress_passed" -eq 1 ]
}

fails_tunnel=0; fails_target=0; fails_slow=0; last_action=0
[ -f "$STATE" ] && . "$STATE" 2>/dev/null || true

now=$(date +%s)
if run_full_probe; then
  log "проверка OK: туннель=$neutral цель=$code (${t}s, выход $egress_detail, лимит ${MAX_LATENCY}s)"
  echo "fails_tunnel=0 fails_target=0 fails_slow=0 last_action=$last_action" > "$STATE"
  exit 0
fi

# Confirm degradation 3s later in the same run instead of waiting a full timer interval.
first_diag="туннель=${neutral:-000} цель=${code:-000} ${t}s ($egress_detail)"
sleep 3
if run_full_probe; then
  log "проверка OK после 3s-подтверждения (первый зонд: $first_diag; повтор: $egress_detail)"
  echo "fails_tunnel=0 fails_target=0 fails_slow=0 last_action=$last_action" > "$STATE"
  exit 0
fi

if ! is_ok "$neutral"; then
  fails_tunnel=$((fails_tunnel + 2)); fails_target=0; fails_slow=0
  log "туннель НЕ отвечает (code=${neutral:-000}, повтор=${first_diag})"
elif ! is_ok "$code"; then
  fails_target=$((fails_target + 2)); fails_slow=0
  log "туннель OK (${neutral}), цель недоступна (code=${code:-000})"
elif [ "$egress_passed" -eq 0 ]; then
  fails_target=$((fails_target + 2)); fails_slow=0
  log "туннель OK (${neutral}), деградация/фильтрация выхода ($egress_detail)"
else
  fails_slow=$((fails_slow + 2)); fails_target=0; fails_tunnel=0
  log "цель отвечает медленно (${t}s >= ${MAX_LATENCY}s)"
fi

if [ $((now - last_action)) -lt 60 ]; then
  echo "fails_tunnel=$fails_tunnel fails_target=$fails_target fails_slow=$fails_slow last_action=$last_action" > "$STATE"
  exit 0
fi

if [ "$fails_tunnel" -ge 2 ] || [ "$fails_target" -ge 2 ] || [ "$fails_slow" -ge 2 ]; then
  sess_ts=$(tr -d '[:space:]' < /run/warp-session.start 2>/dev/null || echo 0)
  case "$sess_ts" in ''|*[!0-9]*) sess_ts=0;; esac
  if [ ! -f /run/warp-healthy ] || [ $(( $(date +%s) - sess_ts )) -lt 20 ]; then
    log "туннель уже восстанавливается/только что поднят — отменяю лишний рестарт"
    echo "fails_tunnel=0 fails_target=0 fails_slow=0 last_action=$now" > "$STATE"
    exit 0
  fi
  log "маршрут деградировал (fails=$fails_target tunnel=$fails_tunnel slow=$fails_slow) — быстрый перебор ECMP"
  rm -f /run/warp-healthy /run/warp-egress-ok /run/warp-rotated /run/warp-reroll-fast /run/warp-egress-tries
  systemctl restart usque
  wait_runner_settled || true
  if run_full_probe; then
    log "после рестарта маршрут восстановлен (туннель=$neutral цель=$code ${t}s $egress_detail)"
    echo "fails_tunnel=0 fails_target=0 fails_slow=0 last_action=$now" > "$STATE"
    exit 0
  fi
  if [ "$AUTO_ROTATE" = "1" ]; then
    log "быстрый перебор не помог ($egress_detail) — запускаю ротацию IP"
    rotate_now
  else
    log "рестарт не помог, автосмена IP отключена"
  fi
  echo "fails_tunnel=0 fails_target=0 fails_slow=0 last_action=$now" > "$STATE"
  exit 0
fi

echo "fails_tunnel=$fails_tunnel fails_target=$fails_target fails_slow=$fails_slow last_action=$last_action" > "$STATE"
WATCHEOF
  chmod +x /usr/local/bin/warp-watch.sh
  touch /var/log/warp-watch.log
  chmod 0644 /var/log/warp-watch.log

  # systemd timer
  cat > /etc/systemd/system/warp-watch.service <<'EOF'
[Unit]
Description=Cloudflare WARP Tunnel Watchdog
After=network.target

[Service]
Type=oneshot
ExecStart=/usr/local/bin/warp-watch.sh
EOF

  cat > /etc/systemd/system/warp-watch.timer <<EOF
[Unit]
Description=Run Cloudflare WARP Tunnel Watchdog periodically

[Timer]
OnBootSec=1min
OnUnitActiveSec=${CHECK_INTERVAL}min
AccuracySec=10s

[Install]
WantedBy=timers.target
EOF

  systemctl daemon-reload
  if systemctl enable --now warp-watch.timer 2>/dev/null; then
    # Таймер systemd основной: резервный cron только дублировал бы проверки.
    { crontab -l 2>/dev/null || true; } | grep -v "warp-watch.sh" | crontab - 2>/dev/null || true
  else
    { crontab -l 2>/dev/null | grep -v "warp-watch.sh" || true; echo "*/${CHECK_INTERVAL} * * * * /usr/local/bin/warp-watch.sh"; } | crontab - 2>/dev/null || true
  fi
}

install_info_script() {
  cat > /usr/local/bin/warp-info.sh <<'INFOEOF'
#!/bin/bash
# Informational diagnostics & non-destructive endpoint stability report for WARP (IPv4 MASQUE).
set -u
IFACE="${IFACE:-warp}"
LOG="${WARP_LOG:-/var/log/warp-watch.log}"
USQUE_BIN=/usr/local/bin/usque
USQUE_CONF=/etc/usque/config.json
[ -f /etc/usque/warp.env ] && . /etc/usque/warp.env 2>/dev/null || true

ep=$(tr -d '[:space:]' < /etc/usque/endpoint 2>/dev/null || echo "?")
port=$(tr -d '[:space:]' < /etc/usque/port 2>/dev/null || echo "?")
sni=$(tr -d '[:space:]' < /etc/usque/sni 2>/dev/null || echo "?")
trmode=$(tr -d '[:space:]' < /etc/usque/transport 2>/dev/null || echo "http2")
svc_state=$(systemctl is-active usque 2>/dev/null || echo "inactive")
watch_state=$(systemctl is-active warp-watch.timer 2>/dev/null || echo "inactive")
now=$(date +%s)
sess_start=""
[ -r /run/warp-session.start ] && sess_start=$(tr -d '[:space:]' < /run/warp-session.start 2>/dev/null || true)
sess_age="n/a"
case "$sess_start" in ''|*[!0-9]*) ;; *) sess_age="$((now - sess_start))s";; esac

echo "=== WARP Статус ($HOSTNAME) ==="
echo "  Служба: usque=$svc_state | таймер=$watch_state | транспорт=$trmode"
echo "  Текущий эндпоинт: ${ep}:${port} (SNI=${sni}) | сессия=${sess_age}"
echo "  Лимиты warp.env: MAX_LATENCY=${MAX_LATENCY:-5}s CHECK_INTERVAL=${CHECK_INTERVAL:-5}m AUTO_ROTATE=${AUTO_ROTATE:-1}"

if ip link show "$IFACE" >/dev/null 2>&1; then
  mtu=$(cat "/sys/class/net/$IFACE/mtu" 2>/dev/null || echo "?")
  rx=$(cat "/sys/class/net/$IFACE/statistics/rx_bytes" 2>/dev/null || echo 0)
  tx=$(cat "/sys/class/net/$IFACE/statistics/tx_bytes" 2>/dev/null || echo 0)
  echo "  Интерфейс $IFACE: MTU=$mtu RX=$((rx/1024/1024))MB TX=$((tx/1024/1024))MB"

  trace=$(curl --interface "$IFACE" -4 -s --connect-timeout 2 --max-time 3 https://1.1.1.1/cdn-cgi/trace 2>/dev/null || true)
  colo=$(printf '%s\n' "$trace" | awk -F= '/^colo=/{print $2; exit}' | tr -d '\r\n ')
  wip=$(printf '%s\n' "$trace" | awk -F= '/^ip=/{print $2; exit}' | tr -d '\r\n ')
  loc=$(printf '%s\n' "$trace" | awk -F= '/^loc=/{print $2; exit}' | tr -d '\r\n ')
  warp_on=$(printf '%s\n' "$trace" | awk -F= '/^warp=/{print $2; exit}' | tr -d '\r\n ')
  echo "  Выход Cloudflare: colo=${colo:-?} ip=${wip:-?} loc=${loc:-?} warp=${warp_on:-?}"

  api=$(curl --interface "$IFACE" -4 -s -o /dev/null -w '%{http_code} %{time_total}s' --connect-timeout 2 --max-time 4 https://api.telegram.org/ 2>/dev/null || true)
  [ -n "$api" ] || api="000 999s"
  tme=$(curl --interface "$IFACE" -4 -s -o /dev/null -w '%{http_code} %{size_download}B %{time_total}s' --connect-timeout 4 --max-time 7 https://t.me/s/telegram 2>/dev/null || true)
  [ -n "$tme" ] || tme="000 0B 999s"
  yt=$(curl --interface "$IFACE" -4 -s -o /dev/null -w '%{http_code} %{time_total}s' --connect-timeout 2 --max-time 4 https://www.youtube.com/generate_204 2>/dev/null || true)
  [ -n "$yt" ] || yt="000 999s"
  spd=$(curl --interface "$IFACE" -4 -s -o /dev/null -w '%{http_code} %{size_download}B %{speed_download} %{time_total}s' --connect-timeout 2 --max-time 5 "https://speed.cloudflare.com/__down?bytes=524288" 2>/dev/null || true)
  [ -n "$spd" ] || spd="000 0B 0 999s"
  read -r sp_c sp_b sp_bps sp_t <<< "$spd"
  sp_mb=$(awk -v b="${sp_bps:-0}" 'BEGIN{printf "%.2f", b/1048576}')
  echo "  api.telegram.org: $api"
  echo "  t.me/s/telegram:  $tme"
  echo "  youtube/204:      $yt"
  echo "  speed 512KB:      HTTP=$sp_c ${sp_b} ${sp_mb}MB/s (${sp_t})"

  echo "  Telegram DC1..DC5:"
  for dc in "DC1:149.154.175.53" "DC2:149.154.167.50" "DC4:149.154.167.91" "DC5:91.108.56.130" "DC5b:91.108.56.100"; do
    name="${dc%%:*}"; ip="${dc#*:}"
    tcp443=$(python3 - "$IFACE" "$ip" <<'PY' 2>/dev/null || true
import re, socket, subprocess, sys, time
iface, ip = sys.argv[1], sys.argv[2]
m = re.search(r"inet\s+(\S+?)/", subprocess.getoutput(f"ip -4 -o addr show {iface}"))
if not m:
    print("no-ip"); sys.exit(0)
s = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
s.bind((m.group(1), 0))
s.setsockopt(socket.SOL_SOCKET, 25, iface.encode() + b"\x00")
s.settimeout(2.5)
t0 = time.monotonic()
try:
    s.connect((ip, 443))
    print(f"OK({(time.monotonic()-t0)*1000:.0f}ms)")
except Exception:
    print("ERR")
finally:
    s.close()
PY
)
    if [ -z "$tcp443" ]; then
      if timeout 2.5 bash -c "exec 3<>/dev/tcp/$ip/443" 2>/dev/null; then tcp443="OK"; else tcp443="ERR"; fi
    fi
    r=$(curl --interface "$IFACE" -4 -s -o /dev/null -w 'http=%{http_code} conn=%{time_connect}s' --connect-timeout 2.2 --max-time 3 "http://$ip:80/" 2>/dev/null || true)
    [ -n "$r" ] || r="http=000 conn=fail"
    printf "    %-5s %-16s tcp443=%-10s %s\n" "$name" "$ip" "$tcp443" "$r"
  done
else
  echo "  Интерфейс $IFACE не поднят"
fi

if [ -f "$LOG" ]; then
  echo ""
  echo "=== Телеметрия из $LOG ==="
  ok_cnt=$(grep -c "проверка OK" "$LOG" 2>/dev/null || true); [ -n "$ok_cnt" ] || ok_cnt=0
  reroll_cnt=$(grep -cE "rerolling|fast reroll" "$LOG" 2>/dev/null || true); [ -n "$reroll_cnt" ] || reroll_cnt=0
  drift_cnt=$(grep -c "silent reconnect drifted" "$LOG" 2>/dev/null || true); [ -n "$drift_cnt" ] || drift_cnt=0
  rot_cnt=$(grep -c "\[rotate\] попытка" "$LOG" 2>/dev/null || true); [ -n "$rot_cnt" ] || rot_cnt=0
  echo "  Успешных проверок OK: $ok_cnt | Переборов ECMP: $reroll_cnt | Дрейфов reconnect: $drift_cnt | Ротаций: $rot_cnt"
  echo "  Последние успешные эндпоинты:"
  grep "egress OK" "$LOG" 2>/dev/null | tail -n 5 | sed 's/^/    /'
  echo "  Последние предупреждения/переключения:"
  grep -E "degraded|drifted|НЕ отвечает|не помог|fast reroll" "$LOG" 2>/dev/null | tail -n 5 | sed 's/^/    /'
fi

if [ "${1:-}" = "--bench" ]; then
  n="${2:-10}"
  echo ""
  echo "=== Бенчмарк $n случайных (IP, порт, SNI) через socks (без разрыва активного туннеля) ==="
  [ -s "$USQUE_CONF" ] || { echo "Нет $USQUE_CONF"; exit 1; }
  pool="162.159.198.3 162.159.198.5 162.159.198.8 162.159.198.9 162.159.198.11 162.159.198.12 162.159.198.13 162.159.198.20 162.159.198.23 162.159.198.31 162.159.198.42 162.159.198.49 162.159.198.58 162.159.198.105 162.159.198.134 162.159.198.163 162.159.198.180 162.159.198.200 162.159.198.248"
  snis=(vk.com ozon.ru gosuslugi.ru mail.ru)
  ports=(443 500 8443)
  tmp_cfg=$(mktemp /tmp/warp-bench.XXXXXX)
  trap 'rm -f "$tmp_cfg"' EXIT
  foreign=0; dc4=0
  for i in $(seq 1 "$n"); do
    ip=$(printf '%s\n' $pool | shuf -n 1)
    p="${ports[$(( (i - 1) % 3 ))]}"
    s="${snis[$((RANDOM % ${#snis[@]}))]}"
    sed -E 's/("endpoint_h2_v4"[[:space:]]*:[[:space:]]*")[^"]*"/\1'"$ip"'"/; s/("endpoint_v4"[[:space:]]*:[[:space:]]*")[^"]*"/\1'"$ip"'"/' "$USQUE_CONF" > "$tmp_cfg"
    GODEBUG="tlsmlkem=0,tlskyber=0" "$USQUE_BIN" socks -c "$tmp_cfg" --http2 -P "$p" -s "$s" -b 127.0.0.1 -p 19097 -d 1.1.1.1 >/dev/null 2>&1 &
    pid=$!
    colo="?"
    for _ in $(seq 1 25); do
      kill -0 "$pid" 2>/dev/null || break
      if ss -ltn | grep -q ":19097 "; then
        colo=$(curl --socks5-hostname 127.0.0.1:19097 -s --max-time 2 https://1.1.1.1/cdn-cgi/trace 2>/dev/null | awk -F= '/^colo=/{print $2; exit}' | tr -d '\r\n ')
        [ -n "$colo" ] && break
      fi
      sleep 0.12
    done
    dc_ok=0
    if [ -n "$colo" ] && [ "$colo" != "?" ]; then
      bd=$(mktemp -d /tmp/warp-bdc.XXXXXX)
      bpids=""
      for dc in 149.154.175.53 149.154.167.50 149.154.167.91 91.108.56.130; do
        (
          c=$(curl --socks5 127.0.0.1:19097 -s -o /dev/null -w '%{http_code}' --connect-timeout 2.2 --max-time 3 "http://$dc:80/" 2>/dev/null || true)
          case "$c" in 2??|3??|4??) : > "$bd/$dc";; esac
        ) &
        bpids="$bpids $!"
      done
      wait $bpids 2>/dev/null || true
      dc_ok=$(ls -1 "$bd" 2>/dev/null | wc -l | tr -d ' ')
      rm -rf "$bd"
    fi
    case "$colo" in DME|LED|SVO|VKO|"?"|"") ;; *) foreign=$((foreign + 1));; esac
    [ "$dc_ok" -eq 4 ] && dc4=$((dc4 + 1))
    tme=$(curl --socks5-hostname 127.0.0.1:19097 -s -o /dev/null -w '%{http_code}/%{time_total}s' --max-time 3 https://t.me/s/telegram 2>/dev/null || true)
    [ -n "$tme" ] || tme="000/999s"
    printf "  [%2d/%d] %-15s port=%-4s sni=%-12s -> colo=%-4s dc=%d/4 t.me=%s\n" "$i" "$n" "$ip" "$p" "$s" "${colo:-?}" "$dc_ok" "$tme"
    kill "$pid" 2>/dev/null || true
    wait "$pid" 2>/dev/null || true
  done
  echo "  Итог бенчмарка: зарубежные PoP=$foreign/$n, полный Telegram DC 4/4=$dc4/$n"
fi
INFOEOF
  chmod +x /usr/local/bin/warp-info.sh
}

setup_routes_and_service
install_preflight_script
install_rotate_script
install_watch_cron
install_info_script

systemctl enable --now usque 2>/dev/null || true
for _ in $(seq 1 35); do
  [ -f /run/warp-healthy ] && break
  sleep 1
done

echo "--- Подбор рабочего WARP IP ---"
ROTATE_LOG_TO_WATCH=0 MAX_LATENCY="${MAX_LATENCY:-5}" bash /usr/local/bin/warp-rotate.sh || true

WARP_IP="$(get_ip "$IFACE")"
WARP_COUNTRY="$(get_country "$IFACE")"
echo "  WARP IP: $WARP_IP${WARP_COUNTRY:+ (страна: $WARP_COUNTRY)}"

CHECK_TARGET="${CHECK_URL:-https://api.telegram.org/}"
RES=$(curl --interface "$IFACE" -4 -sS -o /dev/null -w '%{http_code} %{time_total}' --max-time 6 "$CHECK_TARGET" 2>/dev/null) || RES="000 999"
read -r CODE t <<< "${RES:-000 999}"
echo "  $CHECK_TARGET → HTTP ${CODE:-000} (${t:-0}s, лимит ${MAX_LATENCY:-5}s)"

CHECK_INTERVAL="${CHECK_INTERVAL:-5}"
echo "--- Сторож WARP ---"
echo "  сторож установлен: каждые ${CHECK_INTERVAL} мин"

# Прогон сторожа сразу для начального заполнения лога
bash /usr/local/bin/warp-watch.sh 2>/dev/null || true

LOG=/var/log/warp-watch.log
touch "$LOG" 2>/dev/null || true
{
  echo ""
  echo "========================================="
  echo "  Установка WARP завершена $(date '+%F %T')"
  echo "  WARP IP: $WARP_IP${WARP_COUNTRY:+ (страна: $WARP_COUNTRY)}"
  echo "  Сторож: каждые ${CHECK_INTERVAL} мин, цель: ${CHECK_TARGET:-https://api.telegram.org/}"
  echo "========================================="
  echo ""
} >> "$LOG"

echo "--- Установка WARP успешно завершена ---"
