#!/bin/sh
# Updates Setlist-Manager on the Synology: fetches the latest version from GitHub and,
# if there is one, rebuilds the image and restarts the container.
# With SV_IMAGE in .env it downloads that ready-made image instead of building one.
# Run as root, e.g. by hand from a task in the DSM Task Scheduler (Run):
#   sh /volume1/docker/setlist-manager/app/synology/update.sh        # only if there is a new version
#   sh /volume1/docker/setlist-manager/app/synology/update.sh -f     # always rebuild (not needed with SV_IMAGE)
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

compose() {
	if docker compose version >/dev/null 2>&1; then
		docker compose "$@"
	else
		docker-compose "$@"
	fi
}

old=$(git rev-parse HEAD)
git pull --ff-only --quiet
new=$(git rev-parse HEAD)

# Last entry wins, as in Docker Compose; without quotes, spaces and the CR of a Windows editor.
image=$(sed -n 's/^[[:space:]]*SV_IMAGE=//p' .env | tail -n 1 | sed 's/[[:space:]]#.*//' | tr -d "\"'[:space:]")
if [ -n "$image" ]; then
	# The image can be newer although the source code is not: GitHub publishes it some minutes after the merge.
	export SV_IMAGE="$image"
	compose pull --quiet
	compose up -d --no-build
	docker image prune -f >/dev/null
	revision=$(docker image inspect --format '{{index .Config.Labels "org.opencontainers.image.revision"}}' "$image")
	echo "Setlist-Manager runs $image ($(git log -1 --format='%h %s' "$revision" 2>/dev/null || echo "$revision"))."
	case $image in
	*:dev)
		if [ "$revision" != "$new" ]; then
			echo "GitHub has not published the image for the latest version yet: $(git log -1 --format='%h %s')."
			echo "Run this again in a few minutes."
		fi
		;;
	esac
	exit 0
fi

if [ "$old" = "$new" ] && [ "${1:-}" != "-f" ]; then
	echo "Setlist-Manager is up to date ($(git log -1 --format='%h %s'))."
	exit 0
fi

echo "New version:"
git log --format='  %h %s' "$old..$new"
# The app shows it as its version.
export SV_COMMIT="$new"
compose up -d --build
docker image prune -f >/dev/null
echo "Setlist-Manager updated to $(git log -1 --format='%h %s')."
