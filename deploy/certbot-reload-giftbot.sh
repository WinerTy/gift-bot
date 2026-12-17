#!/bin/sh
set -eu

# Do not reload nginx for unrelated certificates already managed on this VPN server.
case "${RENEWED_LINEAGE:-}" in
    /etc/letsencrypt/live/gift.winerty.ru|/etc/letsencrypt/live/gift.hellsoon.ru)
        nginx -t
        systemctl reload nginx
        ;;
esac
