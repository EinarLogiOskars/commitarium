# Mayka everywhere: one standing call

A call with Mayka belongs to the chat it started in (`useCall` in
`ChatView`): leaving that chat for Apps, the Marketplace or another project
ends it, and what she can do in the call is what that one chat can do. The
user wants the opposite on a computer: start a call once, and have her on
hand for every project while they work, in Commitarium or elsewhere. She
idles while they are silent, wakes on "Hey Mayka", and speaks up when
something lands.

Mayka's own chat (top level, `mayka`) is the natural place for it, but today
it can do almost nothing in a project: it creates apps, researches and
handles the server's cards, sees one line per project, and never hears a
project's events. So the first step is on the server.

## Decisions

- **[E-D1] Mayka's own chat reaches every project.** It works as a
  workspace's chat does over its members (ONE_MAYKA_PLAN, Decision 3), with
  every project as a member: each action on a project names it in
  `project_id` and is applied exactly as if that project's own chat had
  proposed it, under that project's say. Only her own chat gets this; the
  loose chats at the top level stay as they are, since each becomes a
  project. Goals and plan mode stay in a project's chats, as for a
  workspace.
- **[E-D2] Her state there is short.** Every project in full would be too
  much to read on each turn, and a call waits on it. She gets each project's
  line as now, plus its work that is not finished (running, waiting for the
  user, failed), and in full only the project the user is looking at.
- **[E-D3] A message can say where the user is.** The app sends the project
  on screen with a message to her own chat (`viewing`), so "deploy this" and
  "what is running here" need no name. It is told to her as a fact, not
  kept.
- **[E-D4] No code in her own chat.** It gets no checkout of any project.
  A question that needs the code is for that project's chat, or a helper.
- **[E-D5] Work she starts there reports there.** Events already go to the
  chat whose action made the work; her own chat becomes one of them. Other
  projects' events keep going where they go now.
- **[E-D6] One call for the whole app, on a computer.** The call is held
  above the pages and always talks to her own chat, whatever is on screen.
  Call Mayka in any chat starts that same call. A phone keeps the call it
  has, in the chat on screen, until this has been lived with.
- **[E-D7] Standby, and "Hey Mayka".** After a short silence the call
  stands by: the picture shows it, and nothing said reaches her. A remark
  that begins with her name wakes her, and the rest of it is the request.
  She stays awake for a short while after each reply, so a follow-up needs
  no name. In standby each remark still goes to the server's recognition to
  look for her name, and is dropped there if it is not; no model is asked.
  The wake word works only inside a call the user started.
- **[E-D8] She speaks up when something lands.** What is worth saying is
  what already notifies (`notify` on the attention list): work finished and
  waiting, a failure, a merge. The app tells her own chat what landed and
  she is woken for a turn to say it herself, briefly and with a word for
  the user's attention: so it is in her chat and in her context. (First
  built as a line of the app's own with no turn of hers; that line is now
  only what the call says when she cannot be reached.) Replies of her own
  to work she started are said as now.

## Phases

- **E1. Her own chat acts everywhere (server).** `project_id` accepted and
  checked in her own chat, approval retargeted to the named project, the
  state of E-D2, her instructions there, `viewing` on a message, and events
  of work she started. Tests beside the workspace's.
- **E2. The app-wide call (desktop).** The call engine held in `App`, with
  her own chat as its target; the call's bar and screen outside any chat;
  the own window (#372) as it is; Call Mayka everywhere starts it; `viewing`
  sent with each remark.
- **E3. Standby and "Hey Mayka" (desktop).** The standby state in the call
  engine and the picture, the name check on each remark, the awake window.
- **E4. Speaking up.** Announcing attention items on a standing call, and
  handing her what was announced.

Each phase is its own pull request. E2 builds on voice for the computer
(#371) and the call's own window (#372).

## Not in this plan

- A wake word with no call running, or one heard on the device itself.
- The phone: iOS limits a microphone held open in the background.
- Reading a project's code from her own chat.
