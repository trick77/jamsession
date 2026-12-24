#!/bin/sh
# Installs the Mac worker: the binary into ~/.local/bin and the launchd agent that keeps it running
# (~/Library/LaunchAgents/com.trick77.jamsession-worker.plist). Run again to update.
#
#   deploy/worker/install.sh <built binary>
set -eu

agent=com.trick77.jamsession-worker
bin=${1:?usage: install.sh <built binary>}
here=$(cd "$(dirname "$0")" && pwd)
plist="$HOME/Library/LaunchAgents/$agent.plist"
domain="gui/$(id -u)"

command -v ffmpeg >/dev/null 2>&1 || [ -x /opt/homebrew/bin/ffmpeg ] ||
	{ echo "ffmpeg not found: brew install ffmpeg (the worker does not start without it)" >&2; exit 1; }

install -d "$HOME/.local/bin" "$HOME/Library/LaunchAgents"
install -m 0755 "$bin" "$HOME/.local/bin/jamsession-worker"
sed "s|@HOME@|$HOME|g" "$here/$agent.plist" >"$plist"

# bootout returns while launchd still tears the old agent down (the worker's HTTP drain alone is 10 s);
# bootstrapping then fails with "5: Input/output error". Wait until launchd no longer knows the agent (print exits
# 113), SIGKILL it after 15 s; any other print error is shown as is.
launchctl bootout "$domain/$agent" 2>/dev/null || true
i=0
while :; do
	rc=0
	launchctl print "$domain/$agent" >/dev/null 2>&1 || rc=$?
	[ "$rc" -eq 113 ] && break
	[ "$rc" -ne 0 ] && { echo "launchctl print $domain/$agent: exit $rc" >&2; exit 1; }
	i=$((i + 1))
	[ "$i" -eq 30 ] && { launchctl kill SIGKILL "$domain/$agent" 2>/dev/null || true; }
	[ "$i" -ge 40 ] && { echo "$agent is still loaded after 20 s" >&2; exit 1; }
	sleep 0.5
done
launchctl bootstrap "$domain" "$plist"
echo "$agent running; log: $HOME/Library/Logs/jamsession-worker.log"
