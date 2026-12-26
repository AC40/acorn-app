#!/bin/zsh
# Runs a command on the Mac inside the logged-in user's GUI session (launchd
# domain gui/<uid>) and waits for it. Over SSH the login keychain is locked
# (codesign fails with errSecInternalComponent); in the GUI session it is not.
#
#   Tools/gui-run.sh 'xcodebuild ... build'
#
# Prints the command's output and exits with its exit code. When this script is
# stopped, the command is stopped too.
set -u
dir="$HOME/acorn-build/gui-run"
mkdir -p "$dir"
id="$$-$RANDOM"
label="app.acorn.guirun.$id"
job="gui/$(id -u)/$label"
script="$dir/$id.sh"
log="$dir/$id.log"
pid_file="$dir/$id.pid"
done_file="$dir/$id.done"
plist="$dir/$id.plist"
{
  echo '#!/bin/zsh'
  echo "echo \$\$ > ${(q)pid_file}"
  echo "export PATH=/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin"
  echo "cd ${(q)PWD}"
  echo "( $* ) > ${(q)log} 2>&1"
  # Renamed when it is complete, so that nobody reads half of it.
  echo "echo \$? > ${(q)done_file}.new; mv ${(q)done_file}.new ${(q)done_file}"
} > "$script"
chmod +x "$script"
cat > "$plist" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>Label</key><string>$label</string>
<key>ProgramArguments</key><array><string>$script</string></array>
<key>RunAtLoad</key><true/>
</dict></plist>
EOF
clean_up() {
  launchctl bootout "$job" 2>/dev/null
  rm -f "$script" "$plist" "$log" "$pid_file" "$done_file" "$done_file.new"
}
trap clean_up EXIT
trap 'exit 143' HUP INT TERM
launchctl bootstrap "gui/$(id -u)" "$plist" || { echo "launchctl bootstrap failed (is the user logged in?)"; exit 1; }
until [ -f "$done_file" ]; do
  sleep 2
  # A logout or a kill ends the job before it can write its exit code.
  if [ -s "$pid_file" ] && ! kill -0 "$(cat "$pid_file")" 2>/dev/null && [ ! -f "$done_file" ]; then
    cat "$log"
    echo "The command was ended from outside (did the user log out?)."
    exit 1
  fi
done
cat "$log"
exit "$(cat "$done_file")"
