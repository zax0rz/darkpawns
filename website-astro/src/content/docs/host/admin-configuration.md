---
title: "Configuration settings"
description: "Change operator settings, back up or restore their bundle, and understand which changes need a restart on a managed or checkout server."
type: explainer
audience: operators
verified: v0.1.8
---

Configuration is under **Staff tools** and requires implementor access
(level 40). It changes settings for the running server. For the portable
release transaction, see [Update your server](/docs/host/update-server/).

## Choose where to change a setting

On a managed instance, use the **Network** card to enable or disable telnet,
TLS telnet, or WHOD (the separate player-list listener), set their ports, and
choose whether each listener is local or public. The HTTP address and port are
read-only here. Change them while the world is stopped.

On a checkout deployment, the Network card is read-only and points to the
server command-line flags. Exported environment settings continue to take
precedence over the settings file.

This capture shows the editable **Sessions & limits** card in the local
checkout preview. The Network card is read-only in that mode; this isn't a
managed-instance view.

![The Sessions & limits configuration card in the local checkout preview, with editable login and connection limits.](/media/docs/admin-configuration.png)

Other groups cover proxy trust, browser origins, staff-log notifications, and
contact-form delivery.

## Apply changes

Each setting says whether it takes effect live or needs a restart. Settings
marked for restart show which fields will change and how many players are
online. Choose **Apply and restart** to save them. The launcher saves players,
restarts the world, and checks that the requested listeners answer. If a
listener can't start, it restores the previous settings and restarts with
them.

The Network card refuses port collisions. Before making a listener public,
review the exposure change it shows.

:::caution
Plaintext telnet sends passwords without encryption. Configure a TLS listener and give players its port and a compatible client when you need encrypted telnet.
:::

## MUDcast broadcasting

The **MUDcast broadcasting** card lets a HIGOD set the most a player's
broadcast may include. Each player still starts their own broadcast and can
share less. Nothing here changes what anyone sees in the game.

- **Allow broadcasting** lets players start broadcasts. The server also needs
  a MUDcast hub URL configured separately (`DP_MUDCAST_HUB_URL` on a direct
  install, or `mudcast-hub.url` in the instance folder on a portable
  instance). Until then the card says nobody can broadcast yet.
- **Minimum delay (seconds)** sets how far viewers run behind the game, from
  0 to 3600. The server default is 30. The saved value is a minimum, not the
  final delay: a deployment floor (`DP_MUDCAST_MIN_DELAY`), a larger delay
  requested by the client, or a larger hub minimum can raise the effective
  delay. Broadcasters see the hub's effective delay when the stream goes live.
- **Adventure** covers **Combat**, **Prompt**, **Equipment** and **Socials**
  (on in first-run settings), plus **Score** (**Standard** by default; **Full**
  adds wealth and clan details, **Off** hides score output). **Inventory**,
  **Eating and drinking**, **Failed moves and doors**, **Shopping** and
  **Auto-loot** are off by default and need two yeses: this card and the
  player's own `dp share` choice before pairing.
- **Equipment** streams items the player can see by their world name. Named
  items keep the `(blue glow)`, `(yellow glow)` and `(glowing)` tags the
  player sees on their own screen: `(blue glow)` needs the player's
  detect-align affect and `(yellow glow)` needs detect-magic. Viewers can
  therefore tell that the broadcaster has those affects up. An item renamed
  in play, or one the player cannot see, is listed as `Something.` with no
  tags. `(invisible)`, `(humming)` and `(covered)` are never sent.
- **Room speech** defaults to **Mine**, the broadcaster's own room `say`.
  Speech from server aliases, forced commands and orders is left out.
  **Everyone** and **Public channels** are unavailable because the server
  cannot yet confirm each speaker agrees to be broadcast.

Tells, replies, whispers, asks, other players' speech, freeform emotes,
public channels, group and clan chat, mail, private notes, staff traffic,
logins and passwords, editor and admin text, and raw command input are never
broadcast.

Settings and stream announcements are locked while any broadcast is live or
pairing. Stop every broadcast and cancel pending pairings before saving.
A save is also refused if another operator saved first: discard your edits
to load the saved values.

### Discord stream announcements

**Discord stream announcements** on this card holds **Announce new streams**,
the operator's consent for go-live announcements (saved in the notification
routing as `announce_stream_live`). The switch is off by default.

It turns on only when the **Discord alerts** destination on
[Notifications](/docs/host/notifications/) is set up and enabled. The switch
never enables that destination itself. Pausing the destination, replacing its
webhook or removing its credentials turns announcements off, so a new webhook
needs the switch turned on again. Turning it on leaves the channel's other
alert subscriptions unchanged. A restart turns announcements off as well
while the webhook comes from the server environment, so save the webhook on
the Notifications page to keep the consent across restarts.

An announcement still needs two more yeses: the broadcaster must request it
for that stream (`dp live discord on` in the Dark Pawns Mudlet package
1.7.0), and the hub must list the stream as publicly watchable after its
delay. Each announcement is one line with the broadcaster's public character
name and the hub watch link, never the title, a room or stream content. The
broadcaster's per-stream opt-in is never saved for later streams.

## Back up or restore settings

Choose **Download bundle** to export settings, the revision, and server version.
Secrets are excluded. To restore, choose **Upload bundle**, review the
field-by-field comparison, then confirm the apply step. Unknown keys are shown
but ignored; saved secrets remain unchanged.

## How it works

Saves use revision checks. If another operator saves first, reload before
applying your changes. On a checkout server, the first run imports its current
environment into the settings file; later environment exports still override
their matching fields.

Secret fields are write-only and encrypted beside the settings file. A save
keeps the prior file as `settings.json.previous`; a damaged settings file makes
the server use defaults and refuse further saves until it's repaired. The
server records each change in its audit log, which the History card displays.
