#!/bin/sh
set -eu

source_config=/run/config/exim.conf
if [ ! -r "$source_config" ]; then
  echo "missing Exim configuration at $source_config" >&2
  exit 78
fi

install -o root -g root -m 0644 "$source_config" /etc/exim/exim.conf
if ! grep -Eq '^[[:space:]]*log_file_path[[:space:]]*=' /etc/exim/exim.conf; then
  awk '
    /^begin[[:space:]]/ && !inserted {
      print "log_file_path = syslog"
      inserted = 1
    }
    { print }
    END {
      if (!inserted) print "log_file_path = syslog"
    }
  ' /etc/exim/exim.conf > /etc/exim/exim.conf.tmp
  mv /etc/exim/exim.conf.tmp /etc/exim/exim.conf
fi

if [ ! -r /run/config/relay.json ]; then
  echo "missing HTTP relay configuration at /run/config/relay.json" >&2
  exit 78
fi

mkdir -p /var/spool/exim/input /var/spool/exim/msglog /var/spool/exim/db
chown -R exim:exim /var/spool/exim

busybox syslogd -n -O - &

if [ -r /run/secrets/relay_password ]; then
  install -o exim -g exim -m 0400 /run/secrets/relay_password /run/config/relay_password
fi

exec "$@"
