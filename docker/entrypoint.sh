#!/bin/sh
# Prepares the data volume and starts Spot++ as the user given by PUID and
# PGID, so files on the volume belong to that user on the host.
set -eu

PUID="${PUID:-1000}"
PGID="${PGID:-1000}"
DATA_DIR="${SPOTPP_DATA_DIR:-/data}"

if [ "$(id -u)" = "0" ]; then
  # Running Spot++ itself as root would give anyone who finds a hole in it
  # root inside the container.
  if [ "$PUID" = "0" ] || [ "$PGID" = "0" ]; then
    echo "spotpp: PUID and PGID must not be 0 (root). Use the IDs of a normal user, for example 1000." >&2
    exit 1
  fi
  mkdir -p "$DATA_DIR"

  # Only Spot++ writes to this volume, so it can be given to the right user.
  # Only walk it when the owner of the top level is wrong.
  if [ "$(stat -c %u:%g "$DATA_DIR")" != "$PUID:$PGID" ]; then
    chown -R "$PUID:$PGID" "$DATA_DIR"
  fi

  # The master key must be readable for the app user, and for nobody else
  # on the host.
  if [ -f /run/secrets/spotpp_master_key ] && ! su-exec "$PUID:$PGID" test -r /run/secrets/spotpp_master_key; then
    echo "spotpp: /run/secrets/spotpp_master_key is not readable for user $PUID:$PGID." >&2
    echo "spotpp: on the host, run:  chown $PUID:$PGID spotpp_master_key && chmod 0400 spotpp_master_key" >&2
    exit 1
  fi

  exec su-exec "$PUID:$PGID" /usr/local/bin/spotpp "$@"
fi

exec /usr/local/bin/spotpp "$@"
