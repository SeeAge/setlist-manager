#!/bin/sh
# Updates Setlist-Manager on the Synology: fetches the latest version from GitHub and,
# if there is one, rebuilds the image and restarts the container.
# Run as root, e.g. by hand from a task in the DSM Task Scheduler (Run):
#   sh /volume1/docker/setlist-manager/app/synology/update.sh        # only if there is a new version
#   sh /volume1/docker/setlist-manager/app/synology/update.sh -f     # always rebuild
# The data (folder data) and .env are not touched.
set -eu
APP_DIR=$(cd "$(dirname "$0")/.." && pwd)
cd "$APP_DIR"
export GIT_TERMINAL_PROMPT=0
# The clone may belong to another user than root (Task Scheduler): mark it as safe.
git config --global --get-all safe.directory 2>/dev/null | grep -qx "$APP_DIR" ||
	git config --global --add safe.directory "$APP_DIR"

if [ ! -f .env ]; then
	echo "ERROR: $APP_DIR/.env is missing (template: .env.example)." >&2
	exit 1
fi

old=$(git rev-parse HEAD)
git pull --ff-only --quiet
new=$(git rev-parse HEAD)

if [ "$old" = "$new" ] && [ "${1:-}" != "-f" ]; then
	echo "Setlist-Manager is up to date ($(git log -1 --format='%h %s'))."
	exit 0
fi

echo "New version:"
git log --format='  %h %s' "$old..$new"
if docker compose version >/dev/null 2>&1; then
	docker compose up -d --build
else
	docker-compose up -d --build
fi
docker image prune -f >/dev/null
echo "Setlist-Manager updated to $(git log -1 --format='%h %s')."
