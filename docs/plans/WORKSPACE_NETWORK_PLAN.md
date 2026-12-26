# Projects in a Workspace Reach Each Other

**Status:** agreed 2026-12-25. Both steps built.

A workspace groups projects that belong together, such as an API and the web
app that uses it. Their code could already be read across projects, and work
could wait across them (ONE_MAYKA_PLAN.md, "Across projects"). Their running
apps could not talk: every preview, check and deployment was a closed stack
with a random port, and nothing passed an address along.

## The decision

The workspace is what connects projects. There is no "uses" declaration and
no address handed to the app.

- Each project stays its own Compose project, with its own deploy, data,
  address and check.
- Each workspace has two private Docker networks: one for previews, one for
  the real apps.
- The service a project opens (`x-commitarium-preview`) joins the network of
  its kind. There the project answers to its repository's name as a host
  name: `http://<name>:<the container port it opens>`.
- The name is the same on both networks, so one address in the code finds
  the other project's preview from a preview and its real app from a
  deployment. A test copy never writes into real data.
- Only the project's main preview and its deployment answer to the name. A
  work order's preview, a check and a helper's test copy join without one:
  they reach the others and stand in for nobody.
- The browser talks only to the project it opened. That project's server, or
  its relative-path proxy, calls the other project. Cookies stay same-site,
  and a deployed app passes the other's password or company sign-in without
  an opening in it, since the call never leaves the server.

One shared Compose stack per workspace was considered and dropped: it would
tie the projects' deploys, checks and restarts together, move their stored
data, and make their service names collide.

## How the host does it

The service is connected by hand (`docker network connect --alias`), between
creating the containers (`up --no-start`) and starting them, in every start
path: previews and deployments, checks, and test copies. Naming the network
in the Compose file would also make the service answer to its own service
name there, and one project's `api` would shadow another's.

Failing to join never fails the start. The preview's log says why the other
projects cannot be reached.

## What it costs

Projects in one workspace are no longer closed off from each other: the
opened service of each can call the opened service of the others. Their
databases and other services stay on the project's own network. Projects
outside a workspace are as isolated as before (docs/threat-model.md).

A stack keeps its place until it next starts: a project moved out of a
workspace leaves the network at its next start.

A stack joins only as it starts. A project that was already running when it
or the workspace was set up is brought onto the network by the next start of
any project beside it.

Two projects whose repository names give one host name (`our.week` and
`our-week`) would both answer to it; the note to agents lists only the
first. A project's own service of that name answers before another
project's host name.

A workspace's network is removed by the tidy-up while nothing is on it, and
made again by the next start.

## Steps

1. **The network** (built). Host: `workspace_net.rs`. Coordinator: the note
   on the other projects gives each one's host name and how to call it.
2. **A preview with nothing to open** (built). An API has no page. Its
   Compose file says so: `x-commitarium-preview: {service, port, page:
   false}`. The service it names is the one other projects call, and wins
   over a target the stack remembered before. The stack is built, started,
   checked and published as any app: any HTTP answer on `/` counts. The
   host carries `page` in the preview's status and keeps it on each deploy.
   The app then shows "Running. Nothing to open: this project is an API."
   where Open would be, opens no window, and the server's Apps page leaves
   the project out. Its published address still works, for clients outside
   the workspace.

## Not in this plan

- A native phone app: it runs outside the server and needs the API's public
  address and a real sign-in.
- Starting the other project's preview when it is not running.
- Checking the contract between projects. The OpenAPI file stays an
  agreement in words.
- One change across two projects at once: the API's work merges first, and
  the other project's work waits for it (`after_project`).
