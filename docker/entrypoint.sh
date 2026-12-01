#!/bin/sh
# Prepares the data volume and starts Spot++ as the user given by PUID and
# PGID, so files on the volume belong to that user on the host.
set -eu

PUID="${PUID:-1000}"
PGID="${PGID:-1000}"
DATA_DIR="${SPOTPP_DATA_DIR:-/data}"

if [ "$(id -u)" = "0" ]; then
  mkdir -p "$DATA_DIR"

  # Only Spot++ writes to this volume, so it can be given to the right user.
  # Only walk it when the owner of the top level is wrong.
  if [ "$(stat -c %u:%g "$DATA_DIR")" != "$PUID:$PGID" ]; then
    chown -R "$PUID:$PGID" "$DATA_DIR"
  fi

  # Docker secrets are mounted as root-only files; make the master key
  # readable for the app user without copying it anywhere.
  if [ -f /run/secrets/spotpp_master_key ] && ! su-exec "$PUID:$PGID" test -r /run/secrets/spotpp_master_key; then
    echo "spotpp: /run/secrets/spotpp_master_key is not readable for user $PUID:$PGID." >&2
    echo "spotpp: give the secret file mode 0444, or set uid/gid on the secret in your compose file." >&2
    exit 1
  fi

  exec su-exec "$PUID:$PGID" /usr/local/bin/spotpp "$@"
fi

exec /usr/local/bin/spotpp "$@"
