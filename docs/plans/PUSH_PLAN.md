# Push notifications

The phone app notifies only while it is open (MOBILE_APP_PLAN M6, D5): it
makes its notifications itself from the attention list, and iOS freezes it
seconds after it leaves the screen. So what happened arrives in a burst when
the app is opened, and a tap on a notification does nothing, because nothing
listens for it. This plan adds real push notifications and makes a tap open
the place the notification is about. It ships in 0.24.0.

## How it fits together

```
coordinator ──(new attention item)──▶ push relay ──▶ APNs / FCM ──▶ phone
     ▲                                                              │
     └────────────── device registers its push token ───────────────┘
```

- **The phone** asks the system for a push token and gives it to the server it
  is paired with, together with which system it is for (Apple or Google).
- **The coordinator** already decides which attention items notify and under
  which category (`item.notify`). When such an item appears it sends one
  message per registered phone to the relay. It keeps the same "announce
  once" rule the app's ledger has, on its side.
- **The relay** is a small stateless service run for all Commitarium servers.
  It holds the publisher's Apple and Google push keys, which cannot be handed
  to every self-hosted server, and passes a message on to APNs or FCM. It
  stores nothing. A push token is the capability to notify that phone: only
  the phone's own server knows it.
- **A tap** carries where to go (project, work order or chat). The app opens
  there, whether it was running or not.

## Decisions

- **[P-D1] The relay is ours, and optional.** A server's setting names the
  relay; the default is Commitarium's. A server with no relay, or one that
  cannot reach it, behaves as today.
- **[P-D2] The text goes through the relay.** Title and body are sent as
  they are. Apple and Google see a notification's text in any case, and
  fetching it on the phone instead needs a second app target on iOS and a
  phone that can reach a homelab from the background, which it often cannot.
  The relay logs no text and keeps no tokens.
- **[P-D3] On a phone, push replaces the app-made notifications.** Once a
  phone has registered a token it stops making its own, so nothing arrives
  twice; a push shows while the app is open too, except for what is on screen.
  The computer keeps its own notifications as they are.
- **[P-D4] Same events as today.** What notifies is what the attention list
  marks: work that needs the user, failures, and finished automatic merges,
  under the same three switches. More kinds (Mayka answered in a chat) come
  after, by the same path.

## Slices

1. **P1 Relay.** `cmd/push-relay`: one endpoint that takes a platform, a
   token, a title, a body and a small data map, and sends it to APNs (token
   auth with the `.p8` key) or FCM (HTTP v1 with a service account). It
   tells the caller when a token is no longer valid, limits how much one
   caller and one token may send, and is deployed beside the Marketplace's
   sign-up service.
2. **P2 Server.** The host knows the paired devices, so it does this: a
   paired device leaves its push token at the gateway (`PUT /push/token`,
   `DELETE` to stop), kept apart from the device list so no other device
   reads it. The host already watches the coordinator's attention list; when
   an item that notifies appears it sends it once to every phone, drops a
   token the relay calls gone, and forgets a revoked device's. The relay's
   address is the publisher's unless `COMMITARIUM_PUSH_RELAY` names another,
   or says `off`.
3. **P3 iPhone.** The app registers for remote notifications and hands its
   token to the server; a tap, on a cold start too, opens the project, work
   order or chat. The notification plugin ignores push notifications on
   purpose, so the token callbacks and the tap come through native code of
   ours. The push entitlement is added for development and release builds.
4. **P4 Android.** The same with Firebase Cloud Messaging: a messaging
   service, the token to the server, and a tap that opens the right place.
   The relay sends notification messages, so Firebase itself shows a push
   that comes while the app is in the background or not running, with none
   of our code needed, and a tap opens the app with the message's data on
   the intent. With the app in front Firebase shows nothing, so our
   messaging service shows the same notification itself.

   The build needs no `google-services.json` and no Google Gradle plugin.
   The app sets Firebase up from four values in
   `desktop/src-tauri/gen/android/firebase.properties`, none of them a
   secret (every installed app carries them), so the publisher fills them in
   and commits the file. All are in the Firebase console under Project
   settings:

   | Key | Where it is |
   | --- | --- |
   | `projectId` | General, Your project: Project ID |
   | `applicationId` | General, Your apps, the Android app `com.einarlogi.commitarium`: App ID (`1:…:android:…`) |
   | `apiKey` | That app's `google-services.json`: `client[0].api_key[0].current_key` |
   | `senderId` | Cloud Messaging: Sender ID (the project number) |

   While any of them is empty the app is built without push: registering is
   refused and the phone notifies by itself while it is open, as before.
5. **P5 What the phone hears, and where a tap leads.** No settings screen of
   its own: the phone uses the notification switch and the three kinds the
   computer has. The kinds go to the server with the token, and the server
   sends that phone only those. Each notification names its server, and the
   chat the work came from (as events about the work are routed). A tap opens
   that chat, not the work order, switching to the notification's server
   first when another is shown. While the app is in front, nothing is shown
   for the work order or chat already on screen. There is no test
   notification: one can be sent through the relay by hand.

## What the publisher sets up once

- An Apple push key (`.p8`) with its key ID, and the Push Notifications
  capability on the app's identifier.
- A Firebase project with the Android app (`com.einarlogi.commitarium`) in
  it: four values from it in `firebase.properties` for the build (P4), and a
  service-account key for the relay.
- The relay's secrets on its server, typed there by the publisher, and a DNS
  name for it.
