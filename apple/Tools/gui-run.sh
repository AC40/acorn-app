#!/bin/zsh
# Runs a command on the Mac inside the logged-in user's GUI session (launchd
# domain gui/<uid>) and waits for it. Over SSH the login keychain is locked
# (codesign fails with errSecInternalComponent); in the GUI session it is not.
#
#   Tools/gui-run.sh 'xcodebuild ... build'
#
# Prints the command's output and exits with its exit code.
set -u
dir="$HOME/acorn-build/gui-run"
mkdir -p "$dir"
id="$$-$RANDOM"
label="app.acorn.guirun.$id"
script="$dir/$id.sh"
log="$dir/$id.log"
done_file="$dir/$id.done"
plist="$dir/$id.plist"
{
  echo '#!/bin/zsh'
  echo "export PATH=/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin"
  echo "cd ${(q)PWD}"
  echo "( $* ) > ${(q)log} 2>&1"
  echo "echo \$? > ${(q)done_file}"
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
launchctl bootstrap "gui/$(id -u)" "$plist" || { echo "launchctl bootstrap failed (is the user logged in?)"; exit 1; }
while [ ! -f "$done_file" ]; do sleep 2; done
launchctl bootout "gui/$(id -u)/$label" 2>/dev/null
cat "$log"
code=$(cat "$done_file")
rm -f "$script" "$plist" "$log" "$done_file"
exit "$code"
