#!/usr/bin/env bash
# Runs Acorn for other people: one small server at Hetzner for each customer,
# made by the same installer that everybody uses.
#
#   tools/hosting.sh new sam            makes the server and prints the link for the customer
#   tools/hosting.sh link sam           a new link (for a lost one, or another device)
#   tools/hosting.sh list               all servers, their address and version
#   tools/hosting.sh update sam|--all   installs the newest version now
#   tools/hosting.sh backup sam         makes a backup and copies it here
#   tools/hosting.sh remove sam         deletes the server and all data on it (asks first)
#
# Needs the program "hcloud", signed in to a project of its own
# (hcloud context create acorn), and an SSH key that this project knows.
#
# Env: HOSTING_KEY   name of the SSH key in the project (required for "new")
#      HOSTING_ZONE  your domain, for example acorn.example: the customer gets
#                    sam.acorn.example, and you add the DNS record that "new"
#                    prints. Without it the name comes from the address (sslip.io)
#      HOSTING_TYPE  server type (cx23), HOSTING_PLACE  location (nbg1)
#      ACORN_RELEASE_URL  take Acorn from another place, and ACORN_RELEASE_KEY
#                    the public key of who signs it there (see deploy/install.sh)
#      HOSTING_BACKUPS  folder for the backups (~/acorn-hosting/backups). A backup
#                    holds all chats and the key to the secrets
set -euo pipefail
cmd="${1:-}"; name="${2:-}"
usage() { sed -n '2,/^set /p' "$0" | sed '$d; s/^# \{0,1\}//'; exit 2; }
fail() { echo "✗ $1" >&2; exit 1; }
command -v hcloud >/dev/null || fail "Install hcloud first: https://github.com/hetznercloud/cli"
server() { echo "acorn-$1"; }
address() { hcloud server ip "$(server "$1")"; }
on() { local n="$1"; shift; ssh -o BatchMode=yes -o StrictHostKeyChecking=accept-new "root@$(address "$n")" "$@"; }
named() { [[ "$name" =~ ^[a-z][a-z0-9-]{1,30}$ ]] || fail "Give the customer a short name of small letters and digits."; }
all() { hcloud server list -l app=acorn -o noheader -o columns=name | sed 's/^acorn-//'; }

case "$cmd" in
  new)
    named; : "${HOSTING_KEY:?Set HOSTING_KEY to the name of your SSH key in the Hetzner project}"
    ! hcloud server describe "$(server "$name")" >/dev/null 2>&1 || fail "There is a server for $name already."
    domain=auto; [ -z "${HOSTING_ZONE:-}" ] || domain="$name.$HOSTING_ZONE"
    release="${ACORN_RELEASE_URL:-https://github.com/AC40/acorn-app/releases/latest/download}"
    if ! hcloud firewall describe acorn >/dev/null 2>&1; then
      hcloud firewall create --name acorn >/dev/null
      for p in "tcp 22" "tcp 80" "tcp 443" "tcp 7881" "udp 7882"; do
        hcloud firewall add-rule acorn --direction in --protocol "${p% *}" --port "${p#* }" --source-ips 0.0.0.0/0 --source-ips ::/0 >/dev/null
      done
    fi
    # With a domain the installer starts when the name points to the machine.
    data="$(mktemp)"; trap 'rm -f "$data"' EXIT
    cat > "$data" <<EOF
#cloud-config
runcmd:
  - - bash
    - -c
    - |
      if [ "$domain" != auto ]; then
        me=\$(curl -4 -fsS --retry 5 https://checkip.amazonaws.com)
        for _ in \$(seq 360); do getent ahostsv4 "$domain" | grep -q "^\$me " && break; sleep 10; done
      fi
      curl -fsSL --retry 5 "$release/install.sh" | ACORN_RELEASE_URL="$release" ACORN_RELEASE_KEY="${ACORN_RELEASE_KEY:-}" ACORN_NAME="$name" ACORN_DOMAIN="$domain" ACORN_HOSTED=1 ACORN_AUTO_UPDATE=1 bash > /var/log/acorn-install.log 2>&1
EOF
    hcloud server create --name "$(server "$name")" --type "${HOSTING_TYPE:-cx23}" --location "${HOSTING_PLACE:-nbg1}" --image ubuntu-24.04 \
      --ssh-key "$HOSTING_KEY" --firewall acorn --label app=acorn --enable-backup --user-data-from-file "$data" >/dev/null
    ip="$(address "$name")"
    [ "$domain" != auto ] && echo "Add this DNS record now:  $domain  A  $ip" || domain="${ip//./-}.sslip.io"
    echo "Waiting for https://$domain …"
    for i in $(seq 120); do
      curl -fsS --max-time 5 "https://$domain/api/info" >/dev/null 2>&1 && break
      [ "$i" != 120 ] || fail "It does not answer. Look at it: ssh root@$ip tail -50 /var/log/acorn-install.log"
      sleep 5
    done
    echo "Send this link to the customer. It works once, for 72 hours:"
    on "$name" acorn pair --link 72h ;;
  link) named; on "$name" acorn pair --link 72h ;;
  list)
    for n in $(all); do printf '%-20s %-16s %s\n' "$n" "$(address "$n")" "$(on "$n" 'acorn version; systemctl is-active acorn' 2>/dev/null | paste -sd' ' || echo 'does not answer')"; done ;;
  update)
    if [ "$name" = --all ]; then
      failed=0
      for n in $(all); do echo "== $n"; on "$n" acorn update || { echo "✗ $n stays on its version" >&2; failed=1; }; done
      exit $failed
    else named; on "$name" acorn update; fi ;;
  backup)
    named; file="$(on "$name" 'acorn backup >/dev/null && ls -t /var/lib/acorn/data/backups/*.acornbackup | head -1')"
    to="${HOSTING_BACKUPS:-$HOME/acorn-hosting/backups}/$name"
    (umask 077; mkdir -p "$to"); scp -q "root@$(address "$name"):$file" "$to/"; echo "$to/$(basename "$file")" ;;
  remove)
    named; hcloud server describe "$(server "$name")" >/dev/null 2>&1 || fail "There is no server for $name."
    read -rp "This deletes the server of $name with all bots and chats. Type the name to go on: " again
    [ "$again" = "$name" ] || fail "Nothing was deleted."
    hcloud server delete "$(server "$name")" ;;
  *) usage ;;
esac
