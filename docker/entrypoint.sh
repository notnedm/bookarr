#!/bin/sh
# Runs the command as PUID:PGID with UMASK (linuxserver.io conventions).
set -eu

umask "${UMASK:-002}"

# Started with `docker run --user`: already unprivileged, nothing to change.
if [ "$(id -u)" -ne 0 ]; then
    echo "bookarr: running as UID $(id -u), GID $(id -g), umask $(umask)"
    exec "$@"
fi

PUID="${PUID:-1000}"
PGID="${PGID:-1000}"
case "$PUID:$PGID" in
    *[!0-9:]*)
        echo "bookarr: PUID and PGID must be numbers" >&2
        exit 1
        ;;
esac
config="${BOOKARR__APP__CONFIGDIR:-/config}"

# (Re)create the user and group "abc" with these ids. Editing the files directly
# works on Alpine and Debian alike, also when another entry already has the id.
{
    sed -i '/^abc:/d' /etc/passwd /etc/group &&
        echo "abc:x:$PGID:" >>/etc/group &&
        echo "abc:x:$PUID:$PGID::$config:/bin/sh" >>/etc/passwd
} 2>/dev/null || echo "bookarr: cannot add user abc (read-only /etc?), continuing with numeric ids" >&2

# Only the config directory: media ownership is the host's business.
mkdir -p "$config"
chown -R "$PUID:$PGID" "$config"

echo "bookarr: starting with UID $PUID, GID $PGID, umask $(umask)"
# Root's HOME is not writable for the new user.
export HOME="$config"
if command -v su-exec >/dev/null; then
    exec su-exec "$PUID:$PGID" "$@"
fi
exec setpriv --reuid="$PUID" --regid="$PGID" --clear-groups "$@"
