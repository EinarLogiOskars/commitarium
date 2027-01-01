# Running Commitarium on a server

Commitarium can run on a Linux server of yours, and your app connects to it.
Work carries on when your computer is off.

You need a server with Ubuntu or Debian, on x86 or ARM, with 2 GB of memory and
20 GB of free disk. 8 GB of memory is better for running agents and previews.

## Install

Run this on the server:

```bash
curl -fsSL https://github.com/EinarLogiOskars/commitarium/releases/latest/download/install-host.sh | sudo sh
```

It installs Docker if you agree, sets up the service, starts everything, and
prints a line starting with `commitarium://`.

In Commitarium, choose **Connect to a server** and paste that line. It works
once, for 5 minutes. To make a new one:

```bash
sudo commitarium-host pair
```

## This computer and your servers

The menu under Commitarium's name shows where you are: **This computer** or one
of your servers. Choose another to switch; only the window reloads. Each keeps
working while you look at another, so a server's agents carry on, and this
computer's do until you quit the app. **Connect a server…** in the same menu
adds another. Settings > Server names a server, for every computer and phone paired with
it, or forgets it on this computer.

## Putting apps online

A server can put your apps on the internet, each at its own address.

1. **Domain, once.** In Settings > Server > Domain, enter a domain you own,
   such as `example.com`. At your DNS provider, add an A record for
   `*.example.com` pointing to the server's address; Settings shows the
   exact record. Names that already have their own records keep them.
2. **Deploy.** On a project's Deployment card, **Deploy** puts the latest
   merged version online. The deployment is separate from the preview: keep
   working in the preview, and deploy when it is ready. Its data is its own.
   The Deployment page deploys an earlier version, or rolls back to one
   deployed before.
3. **Address.** On the Deployment page, choose a name such as `todo` for
   `todo.example.com`, and who can open it: anyone, or only with a password
   you choose. People sign in with the address name as the username.

A deployed app reaches none of Commitarium's own services. To check that on
your server, run `sudo sh check-isolation.sh` from the repository's
`scripts` folder. A server installed before 0.9.5 gets its container firewall
rule by running the install line again.

Commitarium gets a certificate for each address by itself. Ports 80 and 443
must be open, as well as 7443. You can also ask Mayka to deploy; she asks you
first.

## Company sign-in

Besides anyone or a password, an app can open with people's company
accounts, and choose which groups may open it. It is set up once per server,
in Settings > Server > Company sign-in, and nothing of it runs until then.
**Set it up with Mayka**, from an app's Deployment page, walks you through it.

- **Your company's provider.** Microsoft Entra ID, Google Workspace, Okta,
  authentik, Keycloak, Pocket ID, or any other OpenID Connect provider. In
  the provider, add an application for Commitarium with the sign-in address
  Settings shows (`https://sign-in.<your domain>/oauth2/callback`), then give
  Commitarium its issuer, client ID and secret. It checks the provider
  answers before keeping it. With Google, make the consent screen Internal,
  or any Google account could sign in.
- **authentik on this server.** For a company without a provider,
  **Set up authentik** runs authentik on the server at `auth.<your domain>`
  and connects it; you add people and groups in its admin page. It needs
  about 3 GB of memory for itself, so a server of 8 GB or more alongside
  Commitarium and its apps. A small team may prefer Pocket ID, which is
  lighter, run by yourselves and connected as above.

On an app, **Choose groups** lists who may open it; with none, anyone at the
company may. The app receives who signed in, in the `X-Commitarium-User`,
`X-Commitarium-Email`, `X-Commitarium-Username` and `X-Commitarium-Groups`
headers, which no visitor can forge. **Disconnect** is refused while an app
still uses company sign-in; for authentik it stops it, and its people and
groups stay for setting it up again.

## Backups

A server backs itself up each night while no agent is working, into
`backups/` in its data directory: projects, chats, agents' history, deployed
apps' data, and authentik's when it is set up. It always keeps the newest
backup, whatever its size, and older ones while all of them fit in the space
you give them: 1 GB unless you choose more under **Space for backups** in
Settings > Backup. Once a new backup is whole, the oldest are removed until
the rest fit, so a backup that fails costs nothing. When the disk has no room
for a new backup, everything that can be rebuilt is cleared first, then the
oldest backups are removed to make room, never the newest; if that is not enough, none is removed, the backup is not started,
and it is tried again the next night. While that lasts, Mayka is told how old
the newest backup is and why. A deployed app
is paused for the moment its data is copied and then runs on. Settings > Backup lists them, makes one now,
and restores one. They stay on the server, so they do not survive losing it;
a linked repository keeps a copy of the code elsewhere. Agent sign-ins and
device keys are not in a backup.

## Importing a project

On a server, Import project asks for the repository's https address, such as
`https://github.com/you/app.git`, and an access token for a private one.
Commitarium copies it onto the server and links the project to it, so the
two stay in step (see below); the original stays as it is.

## Disk space

The server looks after its own disk. A work order's checkouts go a day after
it merges, and every few hours the server removes earlier releases' images,
preview images unused for two days, and build cache no build has used for
two days. The build cache that is left is held under a tenth of the disk
(no less than 5 GB, no more than 20 GB), least recently used first. A
preview check removes its images when it finishes, and a deleted project's
images go at the next tidy-up. Backups leave out what is installed or built
again: `node_modules` and the like in agents' working copies, and the
runtimes agents' toolchains installed. Every container's log is capped at
30 MB. When less than 5 GB or a tenth of the disk is free, it clears
everything it can rebuild at once. If the disk is still low when a backup is
made, the oldest backups go too, down to the newest one, which always stays:
backups are never what keeps the disk low.

The app on your own computer tidies up the same way, and clears what it can
rebuild when less than 5 GB is free. Docker keeps one build cache for all
your builds, so the build cache of your other projects is trimmed by the same
rule; their images, containers and volumes are never touched.

A full disk does not leave the server down: it starts its services again
whenever they should be running and are not, unless you stopped them.

What only grew with time is kept small as well, on a server and on a computer
alike. Twice a day each agent drops the package downloads it has not used for
two weeks (npm, node-gyp, pip and Go's build cache), Claude Code's records of
conversations it has not written to for thirty days, and its journal of turns
that ended over thirty days ago. The coordinator removes a runtime version a
week after the last project stopped asking for it, the checkouts of a work
order a day after it was closed, and the working directory of a chat session
once the chat has left it. None of this touches a project, a chat, or work
that is paused or waiting.

## A linked repository

On a server, a project's code lives in that server's Forgejo. Link it to a
repository on GitHub or another git host to keep a copy elsewhere and work
on it from both places. On the project's Linked repository card, give the
repository's https address and an access token that can read and push to
it; the token stays on the server. A public repository can be linked without
a token, but then only pulls.

**Pull** brings the commits made there into main. When main has commits of
its own, Mayka merges the two in a work order. **Push** sends main to a branch
you name there, never to its main, and offers to open a pull request from it:
merge that to get your work all the way to main there. Nothing is ever forced, and nothing syncs until you ask.

## Reaching the server

**With Tailscale.** This is the best choice for a server at home, because it
opens no ports. Tailscale puts your machines on a private network. Install it
on the server and on your computer, sign in to the same account on both, then
run the install. It finds the Tailscale address by itself.

**With an open port.** On a VPS, allow TCP port 7443 in its firewall. Leave
every other Commitarium port closed. They listen only inside the server.

Behind a router, the printed address may be a private one. Give the right one:

```bash
sudo commitarium-host pair --address my-server.example.com
```

## Devices

Every device pairs on its own, and each holds its own key. Connections work
only with a paired device. Settings > Server lists your devices, and can revoke
one or add another. On the server:

```bash
sudo commitarium-host devices
```

```bash
sudo commitarium-host revoke <name or fingerprint>
```

If you lose every device, run `pair` on the server.

## Updates

Your app tells you when your server has an update, and you choose when to
install it, from Settings > Server. It waits while work orders run.

If an update goes wrong, run the install line again. It keeps your data.

To install a given release instead of the latest, such as a release
candidate, take the install line from that release and name its version:

```bash
curl -fsSL https://github.com/EinarLogiOskars/commitarium/releases/download/v0.11.0-rc.1/install-host.sh | sudo sh -s -- --version 0.11.0-rc.1
```

A server on a release candidate is offered the release once it is out.

## What runs where

Your code, agent sign-ins and Forgejo all live on the server, so back it up.
The people who run the server can reach them. Previews open in your app as
usual.

Not available on a server: importing a folder from this computer, pulling a
project to a local folder, and Bring in. A linked repository (above) is the
way to keep the code elsewhere.

## Removing it

```bash
curl -fsSL https://github.com/EinarLogiOskars/commitarium/releases/latest/download/install-host.sh | sudo sh -s -- --uninstall
```

This removes the service and leaves your stack and data in `/var/lib/commitarium`.
