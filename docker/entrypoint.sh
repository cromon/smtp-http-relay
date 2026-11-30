#!/bin/sh
set -eu

source_config=/run/config/exim.conf
if [ ! -r "$source_config" ]; then
  echo "missing Exim configuration at $source_config" >&2
  exit 78
fi

install -o root -g root -m 0644 "$source_config" /etc/exim/exim.conf

if [ ! -r /run/config/relay.json ]; then
  echo "missing HTTP relay configuration at /run/config/relay.json" >&2
  exit 78
fi

if [ -r /run/secrets/relay_password ]; then
  install -o exim -g exim -m 0400 /run/secrets/relay_password /run/config/relay_password
fi

exec "$@"
