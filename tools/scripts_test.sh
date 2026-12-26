#!/usr/bin/env bash
# Tests what hosting.sh and public-copy.sh must never do: put the data of a
# customer into a checkout, hide a failed update, or empty a wrong folder.
# "hcloud", "ssh" and "scp" are stand-ins: no server is touched.
set -euo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"
top="$(mktemp -d)"; trap 'rm -rf "$top"' EXIT
bad=0
check() { local name="$1"; shift; if "$@" >/dev/null 2>&1; then echo "ok   $name"; else echo "FAIL $name"; bad=1; fi; }
same() { [ "$1" = "$2" ]; }
export HOME="$top/home" GIT_CONFIG_NOSYSTEM=1; mkdir -p "$HOME" "$top/stubs" "$top/work"

# --- hosting.sh: two customers, the server of ann refuses every command
cat > "$top/stubs/hcloud" <<'S'
#!/usr/bin/env bash
case "$2" in ip) echo "$3" ;; list) printf 'acorn-ann\nacorn-sam\n' ;; esac
S
cat > "$top/stubs/ssh" <<'S'
#!/usr/bin/env bash
case "$*" in *acorn-ann*) exit 1 ;; *"acorn backup"*) echo /var/lib/acorn/data/backups/x.acornbackup ;; esac
S
printf '#!/usr/bin/env bash\necho secret > "${!#}/x.acornbackup"\n' > "$top/stubs/scp"
chmod +x "$top/stubs/"*
hosting() { (cd "$top/work" && PATH="$top/stubs:$PATH" "$root/tools/hosting.sh" "$@"); }
file="$(hosting backup sam)"
check "a backup is not in the current folder" same "$(ls -A "$top/work")" ""
check "backup prints where the file is" test -s "$file"
check "only the owner can open the backups" same "$(stat -c %a "$HOME/acorn-hosting/backups")" 700
code=0; out="$(hosting update --all 2>&1)" || code=$?
check "an update that failed for one server fails" same "$code" 1
check "the other servers are updated all the same" grep -q "== sam" <<<"$out"

# --- public-copy.sh
if [ -e "$root/tools/public-copy.sh" ]; then # not part of the public copy itself
  copy() { ACORN_PRIVATE_WORDS="${words:-}" "$root/tools/public-copy.sh" "$1"; }
  mkdir "$top/other"; git -C "$top/other" init -q; echo work > "$top/other/file"
  code=0; copy "$top/other" 2>/dev/null || code=$?
  check "a repository that is no copy is refused" same "$code" 1
  check "and nothing in it is deleted" test -s "$top/other/file"
  copy "$top/copy" >/dev/null
  check "a copy is made" test -s "$top/copy/README.md"
  check "it can be made again" copy "$top/copy"
  echo edit >> "$top/copy/README.md"
  code=0; copy "$top/copy" 2>/dev/null || code=$?
  check "changes in a copy that are not committed are kept" same "$code-$(tail -1 "$top/copy/README.md")" 1-edit
  git -C "$top/copy" -c user.name=t -c user.email=t@example.com commit -qam old
  code=0; words='Acorn' copy "$top/copy" >/dev/null 2>&1 || code=$?
  check "a private word stops it before the copy changes" same "$code-$(tail -1 "$top/copy/README.md")" 1-edit
fi
exit $bad
