# SMTP to HTTP Email Relay

A small, receive-only SMTP service built with Exim and Go. Exim accepts email for explicitly configured addresses, keeps messages in a durable local queue, and pipes each accepted RFC 822 message to a configurable HTTP endpoint. It is intended as a reusable inbound email adapter for applications and automation.

It does not provide mailboxes, IMAP, POP3, webmail, or general outbound mail. The included configuration is compatible with Rails Action Mailbox's authenticated `:relay` ingress. The HTTP adapter also supports configurable content type, basic/bearer/no authentication, and extra headers for other receiving endpoints that accept the raw message body.

## How delivery works

1. An MX record points a dedicated email domain or subdomain at this server.
2. Exim accepts only the configured recipient domain and complete recipient addresses.
3. Exim stores each message in its persistent queue and runs the Go HTTP relay.
4. The relay POSTs the original message bytes, using the configured content type and authentication.
5. A 2xx response removes the message from Exim's queue. Network failures and non-2xx responses are treated as temporary failures so Exim retries.

## Configuration

1. Copy the safe template: `cp config.example.json config.json`.
2. Edit `config.json` for your HTTP endpoint and authentication. This file is ignored by git.
3. Create `secrets/relay_password` for basic/bearer auth. Compose expects the file to exist even when `auth_type` is `none`; in that case its contents are unused. Keep it out of version control.
4. Edit `config/exim.conf`:
   - `primary_hostname` must be the public mail server hostname.
   - `local_domains` must contain the domain part of the accepted email address.
   - `allowed_recipients` must list each complete accepted address.
5. For public internet mail, mount a valid TLS certificate and key for the MX hostname, then enable the STARTTLS settings in `config/exim.conf`.
6. Confirm the host firewall and provider allow inbound TCP port 25.
7. Start locally with `docker compose up -d --build`.

### HTTP adapter settings

`config.example.json` documents the supported fields:

- `endpoint`: absolute HTTPS URL. Plain HTTP is allowed only for loopback during local development when `allow_insecure_http` is true.
- `auth_type`: `basic`, `bearer`, or `none`. Basic is Action Mailbox compatible by default (`actionmailbox` username); bearer uses the password file as its token.
- `username`: optional Basic auth username.
- `password_file`: path to a mounted secret file when basic or bearer auth is enabled.
- `content_type`: defaults to `message/rfc822`.
- `headers`: optional extra HTTP headers.
- `timeout`, `max_message_bytes`, `allow_insecure_http`.

For Rails Action Mailbox, set the app's `config.action_mailbox.ingress = :relay`, configure the same ingress password in Rails, and use its `/rails/action_mailbox/relay/inbound_emails` URL. Each Action Mailbox application configures its own ingress credentials.

## DNS pattern

For `recipient@inbound.example.com`, publish an MX record for `inbound.example.com` pointing to `mail.inbound.example.com`, then an A record for `mail.inbound.example.com` pointing to the server. Do not change the apex domain's MX records if only the subdomain should use this relay. Configure SPF/DKIM/DMARC separately if this host will send mail; this service is receive-only and does not send outbound mail.

## Test plan

Run these steps in order before publishing MX records:

### 1. Check local config and build

```bash
cp config.example.json config.json
mkdir -p secrets
printf '%s' 'replace-with-a-local-test-secret' > secrets/relay_password
chmod 600 secrets/relay_password
# Edit config.json and config/exim.conf for a local test endpoint and recipient.
# Use an HTTPS test receiver or your Action Mailbox relay URL for the endpoint.
docker compose config
docker compose build
docker compose up -d
docker compose ps
docker compose logs --tail=100 exim
```

Confirm Exim starts and reports its SMTP listener. The configured endpoint must accept the raw request body and return 2xx for success.

### 2. Exercise the HTTP relay adapter

Feed it a small RFC 822 message from inside the container. This should return exit code 0 when the endpoint returns 2xx:

```bash
printf 'From: sender@example.net\r\nTo: recipient@inbound.example.com\r\nSubject: relay smoke test\r\n\r\nhello\r\n' \
  | docker compose exec -T exim /usr/local/bin/email-http-relay
```

To verify retry handling, temporarily point it at an endpoint that returns 503 or is unavailable. The command should return exit code 75 and Exim should retain/retry a queued message. Restore the successful endpoint afterward.

### 3. Send an SMTP message locally

From a machine with `swaks` installed:

```bash
swaks --server 127.0.0.1 --port 25 \
  --from sender@example.net \
  --to recipient@inbound.example.com \
  --header 'Subject: inbound relay smoke test' \
  --body 'Test message'
```

Check Exim logs/queue and confirm the HTTP receiver got the complete raw message. Also verify an unlisted recipient is rejected and cannot be relayed to an unrelated domain.

### 4. Verify end to end with the application

For Action Mailbox, send a real message with a small attachment to the test recipient. Confirm the app creates an inbound email record, preserves headers/body/attachment, and runs the intended mailbox processing. Then simulate an app outage, confirm the Exim queue retains the message, restore the app, and confirm delivery completes.

### 5. Production readiness

Only after the local checks pass: configure TLS, publish the subdomain MX/A records, verify TCP 25 is reachable from an external host, and send a message from an unrelated mail provider. Keep an eye on the queue and logs before handing the address to a sender.

## Operations

- Keep `/var/spool/exim` on persistent storage. Removing it discards queued mail.
- Monitor the queue and logs; Exim retries temporary failures according to `config/exim.conf`.
- The queue is local to this host. Include it in recovery planning.
- Do not expose submission ports or add a broad relay route. The sample accepts only explicitly listed recipients and has no outbound relay router.
- Set realistic message size and queue-retention limits for your workload.

## Deployment with Kamal

The relay runs as an independent Kamal accessory. It does not deploy with the Rails app and does not use Kamal Proxy: Exim publishes host TCP port 25 directly. Its Exim spool is mounted at `/srv/smtp-http-relay/spool`, so queued messages survive container replacement.

### One-time setup

1. Use a Kamal operator checkout of this repository with Kamal 2.11 or newer, Docker Buildx, and SSH access to the target server as `deploy`. The relay can share the Rails server, but remains independently managed.
2. Copy the runtime templates and edit them for the mail domain, accepted recipient, and Rails Action Mailbox endpoint:

   ```bash
   cp config/production.exim.conf.example config/production.exim.conf
   cp config/production.relay.json.example config/production.relay.json
   cp .kamal/secrets.example .kamal/secrets
   mkdir -p secrets
   openssl rand -hex 32 > secrets/relay_password
   chmod 600 secrets/relay_password
   ```

3. Put the same generated password in the Rails Action Mailbox ingress credentials. Edit `.env` with the SSH host/IP, GitHub username, and image release tag. Add a GitHub Container Registry token with package read access to `.kamal/secrets` (and use a token with package write access for publishing). Load the non-secret settings in the shell and authenticate Docker to GHCR:

   ```bash
   cp .env.example .env
   # Edit .env and .kamal/secrets with your values.
   set -a; . ./.env; set +a
   docker login ghcr.io --username "$KAMAL_REGISTRY_USERNAME"
   ```

   Docker prompts for the registry token. `kamal` reads the pull token from `.kamal/secrets`.
4. Build and publish the image, then boot the accessory:

   ```bash
   docker buildx build --platform linux/amd64 \
     --tag "ghcr.io/cromon/smtp-http-relay:${SMTP_HTTP_RELAY_IMAGE_TAG}" \
     --push .
   kamal accessory boot smtp_http_relay
   kamal accessory details smtp_http_relay
   kamal accessory logs smtp_http_relay --lines 100
   ```

Kamal uploads the ignored production config and password from the operator checkout. The entrypoint installs the password into the container with read access limited to Exim. Do not commit those runtime files.

### Updating the relay

For a code/image update, choose a new image tag, build and push it, then reboot just this accessory. For a config or credential file update, keep the image tag and reboot the accessory so Kamal uploads the changed files:

```bash
set -a; . ./.env; set +a
export SMTP_HTTP_RELAY_IMAGE_TAG=v0.1.1

docker buildx build --platform linux/amd64 \
  --tag "ghcr.io/cromon/smtp-http-relay:${SMTP_HTTP_RELAY_IMAGE_TAG}" \
  --push .
kamal accessory reboot smtp_http_relay
kamal accessory logs smtp_http_relay --lines 100
```

`kamal deploy` in the Rails repo does not reboot this relay. The Rails app and relay have separate release commands and can be rolled forward independently. Reboot briefly interrupts SMTP acceptance while the container restarts; the persistent Exim queue remains on disk.

Useful operations:

```bash
kamal accessory details smtp_http_relay
kamal accessory logs smtp_http_relay --lines 100
kamal accessory restart smtp_http_relay
kamal accessory stop smtp_http_relay
kamal accessory start smtp_http_relay
```

Avoid `kamal accessory remove` for routine maintenance. It removes the accessory's data directory as well as its container/image and can discard queued mail.

### DNS and server checks

For `spotify.dm@inbound.cromon.digital`, configure the production Exim file to accept `inbound.cromon.digital` and that complete recipient. Publish an MX record for `inbound.cromon.digital` pointing to a mail hostname such as `mail.inbound.cromon.digital`, plus an A record for that hostname to the server. Keep the apex `cromon.digital` Fastmail MX records unchanged. Confirm the provider firewall and server firewall allow inbound TCP 25. If using STARTTLS, place the certificate/key files under `secrets/`, uncomment their file mappings in `config/deploy.yml`, and enable the TLS lines in the Exim config before exposing the MX record.

First verify the running accessory and send a controlled SMTP test from outside the server. End-to-end Action Mailbox processing also requires the Rails app to enable `config.action_mailbox.ingress = :relay` and to use the same ingress password as the relay. Only then send a test email to the actual configured recipient and confirm Rails creates and processes the inbound email.

## Project status

The relay implementation and Kamal accessory deployment are in place. Complete the test plan, validate the container's Exim configuration and STARTTLS behavior, and run an end-to-end message through the chosen endpoint before production use.
