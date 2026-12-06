#!/bin/sh
# Claude Code's Stop hook (.claude/settings.json): after each turn, send the companion the dashboard if
# the store changed (design D23). Quiet when nothing changed or the companion isn't set up. A failure
# prints one line and never holds the session: exit 2 would tell Claude Code to keep going, so it
# becomes 1.
cd "${CLAUDE_PROJECT_DIR:-$(dirname "$0")/..}" || exit 0
[ -d .halcyon ] || exit 0
if [ -x bin/halcyon ]; then
	bin/halcyon push --if-changed
elif command -v halcyon >/dev/null 2>&1; then
	halcyon push --if-changed
else
	exit 0
fi
code=$?
[ "$code" -eq 2 ] && exit 1
exit "$code"
