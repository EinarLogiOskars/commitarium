# Marketplace server

Runs in `/opt/marketplace` on the marketplace VPS (Hetzner CAX11, arm64).
`.env` there holds `DOMAIN=commitarium-marketplace.einarlogi.is`, and what the
push relay needs (below).

- **Forgejo** stores apps and accounts. Its own website stays reachable as an
  admin backdoor; Commitarium uses only its API.
- **marketplace-signup** creates accounts for Commitarium's sign-up screen.
  Forgejo has no public sign-up API, so it holds an admin token
  (`secrets/forgejo-admin-token`, readable by uid 65532). Create it as the
  admin with repository access **All** and **admin: Read and write**; a
  "Public only" token is refused admin actions ("user should be the site
  admin")
  and creates each account inactive until the admin activates it.
- **Caddy** serves HTTPS and sends `/commitarium/*` to marketplace-signup.
- **push-relay** is not part of the marketplace: it passes push notifications
  from Commitarium servers on to phones (`docs/plans/PUSH_PLAN.md`) and runs
  here under its own host name because this is the publisher's one server.

## Deploy marketplace-signup

The image is built on a Mac (arm64, like the server) and copied over:

```sh
docker build -f docker/marketplace-signup.Dockerfile -t commitarium-marketplace-signup:latest .
docker save commitarium-marketplace-signup:latest | ssh root@<server> docker load
ssh root@<server> 'cd /opt/marketplace && docker compose up -d'
```

## Push relay

The relay holds the publisher's Apple and Google push keys and stores nothing
else. Commitarium servers send `POST https://<PUSH_DOMAIN>/commitarium/v1/push`;
`GET https://<PUSH_DOMAIN>/commitarium/v1/health` says which of the two
platforms are set up.

### What the publisher places on the server

A DNS record for the relay's host name, pointing at this server (Caddy gets
its certificate by itself). Then, in `/opt/marketplace`:

| What | Where | From |
| --- | --- | --- |
| The relay's host name | `PUSH_DOMAIN=` in `.env` | the DNS record above |
| Apple push key (`AuthKey_<key ID>.p8`) | `secrets/push/apns-key.p8` | Apple Developer → Certificates, Identifiers & Profiles → Keys, a key with Apple Push Notifications service (APNs) enabled; it can be downloaded once |
| That key's ID | `APNS_KEY_ID=` in `.env` | shown beside the key, and in the file's name |
| Apple team ID | `APNS_TEAM_ID=` in `.env` | Apple Developer → Membership details |
| Firebase service-account key (JSON) | `secrets/push/firebase-service-account.json` | Firebase console → Project settings → Service accounts → Generate new private key, in the project that holds the Android app |

The two files are secrets: type or copy them onto the server yourself, never
into the repository, and make them readable by the relay only (it runs as uid
65532):

```sh
mkdir -p secrets/push
chown -R 65532:65532 secrets/push && chmod 700 secrets/push && chmod 400 secrets/push/*
```

`PUSH_DOMAIN` is required: `docker compose` refuses to start without it, so
that Caddy never serves a site with no name. The rest may come later. A
platform whose file is missing is switched off and the relay answers
`platform_not_configured` for it; a file that is there but broken, or the
Apple key without its key ID and team ID, stops the relay with the reason in
`docker compose logs push`. The keys are read when the relay starts, so after
changing one run `docker compose up -d --force-recreate push`.

The relay sends to the app `com.einarlogi.commitarium`; `APNS_TOPIC` in the
`push` service's environment names another bundle ID. The Firebase project is
the one the service-account file names.

### Deploy push-relay

Built and copied like marketplace-signup. `Caddyfile` and `compose.yml` here
changed with it, so copy those too:

```sh
docker build -f docker/push-relay.Dockerfile -t commitarium-push-relay:latest .
docker save commitarium-push-relay:latest | ssh root@<server> docker load
scp deploy/marketplace/compose.yml deploy/marketplace/Caddyfile root@<server>:/opt/marketplace/
ssh root@<server> 'cd /opt/marketplace && docker compose up -d && docker compose restart caddy'
curl https://<PUSH_DOMAIN>/commitarium/v1/health
```

### What it answers

| Status | `error.code` | Meaning |
| --- | --- | --- |
| 200 | (none: `{"status":"sent"}`) | Apple or Google took the notification |
| 400 | `invalid_request`, `invalid_platform`, `invalid_token`, `invalid_title`, `invalid_body`, `invalid_data`, `payload_too_large` | the request is wrong; nothing was sent |
| 400 | `push_rejected` | Apple or Google refused this notification; sending it again will not help |
| 410 | `token_unregistered` | the phone's token no longer works; the server forgets it |
| 429 | `too_many_pushes` | 240 an hour from one address, 60 an hour to one phone, 20000 an hour from everyone; `Retry-After` says when |
| 415 | `invalid_request` | the request is not `application/json` |
| 502 | `push_unavailable` | Apple or Google could not be reached, or refused the relay's own keys; try later |
| 503 | `platform_not_configured` | this relay has no key for that platform |

It logs one line per notification with the platform, a short hash of the
token and the outcome; never the token or the text.
