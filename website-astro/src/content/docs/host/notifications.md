---
title: "Notifications"
description: "Configure outbound game events, gossip mirroring, and health checks, then inspect delivery evidence and troubleshoot common failures."
type: reference
audience: operators
verified: v0.1.8
---

The Notifications page at `/admin/staff/notifications` is the single place for
every outbound channel this server owns. It needs a current HIGOD access level,
and every change is audited. Each channel is one block with the same parts: an
enable switch, that channel's settings, its write-only credentials, its delivery
evidence, and a test send.

| Channel | What it carries | Destination |
| --- | --- | --- |
| Discord alerts | Selected character observations | A Discord channel webhook |
| Pushover | The same observations, selected independently | A Pushover user or group key |
| Gossip mirror | Every public gossip line | A second Discord channel webhook |
| Healthchecks heartbeat | One check-in a minute | A hosted Healthchecks ping URL |

Nothing is sent until a channel is enabled, and a channel can't be enabled
without credentials. Subscriptions start off.

![Notification settings with event rows and disabled delivery channels in the local preview.](/media/docs/admin-notifications.png)

## Events

Only **Discord alerts** and **Pushover** let you select events. Invisible
staff are excluded from every observation. The gossip mirror sends
public gossip lines; the heartbeat sends its timed check-in.

| Event ID | Observation boundary | Message |
| --- | --- | --- |
| `player.created` | The character is saved for the first time | Avery created a character. |
| `player.login` | The character is admitted to the world | Avery entered the game. |
| `player.logout` | The character leaves the world | Avery left the game. |
| `player.death` | The death path, including raw kills | Avery died. |
| `player.level` | Each level gained through play | Avery reached level 20. |

A login is world entry, not authentication at the menu. A logout is world
departure, so a linkdead character that stays in the game hasn't logged out.
Creation never announces a host, an email address, a password or a location. A
message carries a character name and, for level gains, the new level: no mudlog
free text, no room detail, no IP address. Discord mentions are disabled in the
request payload, so a character named `everyone` can't ping a channel.

## Credentials

Credentials are pasted into the channel block and are write-only: the API never
returns a saved secret, and the page only reports whether one exists and whether
it came from the console or the server environment. Replacing a credential takes
effect immediately, without a restart. Replacing the **Discord alerts** webhook
also turns stream announcements off (see below). Removing a credential also
disables that channel, keeps its event selections, and stops the environment
fallback from being used again.

Credential formats are checked against the provider:

- Pushover takes an application API token and a user or group key, both 30 characters.
- Discord takes a channel webhook URL on `discord.com` with no query string.
- Healthchecks takes a hosted ping URL beginning with `https://hc-ping.com/`.

Provider hosts and paths are restricted, HTTPS is required, and redirects are
refused. Upstream response bodies and credential-bearing URLs never reach the API
errors or the log.

## Where the settings live

`lib/data/notifications.json` holds the routing configuration and the credential
ciphertexts, written atomically. Each credential is stored as
AES-256-GCM ciphertext with a per-channel authenticated context and a fresh
nonce. The master key is a random 32-byte file created on the first credential
save, at `<config-path>.key` unless `DP_NOTIFICATION_KEY_PATH` names
another location. A missing, replaced or unreadable key fails closed.

What keeps other accounts on the machine out of these files depends on the
system:

- **Linux and macOS:** both files are created with mode `0600`, so only the
  account that runs the server can read them. The server refuses a key file that
  its group or other users can access.
- **Windows:** the server sets no permissions of its own and doesn't check them.
  Both files inherit the access rules of the folder they're in. The default world
  folder is under `%LOCALAPPDATA%`, which Windows normally limits to your account,
  administrators and the system. If you put the world anywhere else, check who
  can read that folder: anyone who can read both files can decrypt the
  credentials.

## Test sends

Each block has its own test button, and a test runs while the channel is
disabled. That is deliberate: the moment you paste a webhook is the moment you
want to know it works. A test uses the saved credentials, so save or discard a
pending credential change first.

A test reports **queued**, not delivered. The provider's answer appears under
Delivery once the request completes, and a provider accepting a request isn't
proof that a phone displayed it. The Discord alerts, Pushover and Healthchecks
tests send the usual payload. The gossip test posts one labelled line to the
gossip channel, because that channel is public and a bare test would read as
somebody's gossip.

## Delivery

Delivery is best effort. Events aren't replayed after an outage or a restart, and
a test that arrives during a queue or rate-limit window is skipped rather than
queued behind a backlog. Each block counts what it skipped and shows the last
provider answer, so a silent channel is visible rather than assumed healthy.

The gossip mirror also honours Discord's rate-limit response: after a rejection it
waits for the delay the response asks for and drops lines arriving during that
cooldown. Nothing from Discord returns to the game.

## Gossip mirror

The mirror carries every public gossip line to its own Discord webhook, rendered
the way a level one mortal sees the channel. Nothing is selected: it isn't an
event destination. Mirroring is off until it's enabled, credentials alone never
enable it, and removing the credentials disables it and discards queued lines.

While the mirror is active, the automatic MOTD notice tells players that gossip
echoes to Discord. It's on by default and can be turned off when your own MOTD
already discloses the mirror.

## MUDcast stream announcements

Go-live announcements from MUDcast broadcasts also post to the **Discord
alerts** webhook, but their consent switch is not on this page. A HIGOD
turns on **Announce new streams** under **Staff tools → Configuration** in
**MUDcast broadcasting → Discord stream announcements**, saved as
`announce_stream_live`. See
[Configuration settings](/docs/host/admin-configuration/#mudcast-broadcasting).

The switch is off by default and can only be turned on while the **Discord
alerts** destination is set up and enabled. It never enables the destination
itself. Pausing the destination on this page, replacing its webhook or
removing its credentials turns `announce_stream_live` off. Removing Discord
credentials also disables the destination as usual. Replacing the webhook
leaves the destination enabled, with its event selections. Neither turns
announcements back on: turn **Announce new streams** on again under
Configuration.

The consent belongs to the destination, not to one webhook, so a replacement
withdraws it through the API as well as through the page. A settings save
written before the change is refused, and it cannot carry the old consent
back. A stream the hub listed while the consent was off is never announced,
even if the switch comes back on during that stream.

A webhook from `DP_NOTIFY_DISCORD_WEBHOOK` does not keep the consent across
a restart. Each startup turns `announce_stream_live` off, because the
environment can change the webhook between runs, and the server notes the
withdrawal in its log. The channel's alerts are not affected. To keep the
consent across restarts, paste the webhook under **Discord alerts** on this
page instead. A webhook saved here is the one the consent was given to, so
a restart leaves it on.

A stream is announced only if the operator switch is on, the broadcaster
opted in for that stream, and the hub lists the stream live in its public
directory after its publication delay. The message is one line naming the
broadcaster's public character name and watch link. It never carries the
stream title, a room or stream text, and blackout or panic ends the stream's
chance of an announcement for good. A test send from this page posts a test
line only, never an announcement.

## Healthchecks heartbeat

The heartbeat sends one request a minute while the game loop is progressing, and
stops when the loop stalls or the process dies. [Healthchecks.io](https://healthchecks.io/) notices the missing
check-ins. Configure outage and recovery alerts in Healthchecks so they can reach
you when this server is down: a crashed process can't send its own alert.

Set the check's period to one minute and its grace time to about two. A longer
period hides an outage for that long.

On v1.0.2 and earlier, use a five-minute period and ten minutes of grace instead.
Those versions skip many check-ins while the game is healthy, so the shorter
schedule reports outages that didn't happen.

## Troubleshooting

| Symptom | Cause and fix |
| --- | --- |
| Setup needed, switch disabled | No usable credentials. Paste them in that channel's Credentials group, then enable the channel. |
| Save refused after another admin edited the page | The settings revision moved. Reload settings and reapply your change. |
| Stream announcements stopped on their own | The **Discord alerts** destination was paused, its webhook was replaced or removed, or the server restarted while its webhook came from `DP_NOTIFY_DISCORD_WEBHOOK`. Each one turns the consent off. Turn **Announce new streams** on again under Configuration. To keep it across restarts, save the webhook on this page. |
| Credential save fails with a storage message | The master key is missing, replaced or unreadable, or the settings directory isn't writable by the server account. Restore the matching key file from the same backup as the settings file, then check its access permissions. |
| Every credential save fails on Windows with a message about the encryption key | v1.0.2 and earlier refuse every key file on Windows, including the one they create. Update to a later version. Don't delete the key file: the later version uses it. |
| Test queued but nothing arrives | Check Delivery for the provider's answer. A rejected request records the failure and increments the skipped count. |
| Healthchecks reports an outage while the game is running | On v1.0.2 and earlier, skipped check-ins cause this on a healthy game: use the longer schedule above. Otherwise the loop hasn't progressed for over 30 seconds, or the heartbeat is disabled. Run `darkpawns doctor` or open `/health` to see whether the loop stalled, then check the game's own logs before the ping URL. |
| Gossip lines missing from Discord | The mirror is disabled, its credentials were removed, or Discord asked for a cooldown. Delivery shows the last failure and the skipped count. |

:::caution[Back up the key beside the settings file]
Keep `lib/data/notifications.json` and its `.key` file together in protected backups. Losing the key file makes your saved webhook credentials unreadable; leaking both exposes them. The split protects a leaked config file on its own, not a compromised host or a full backup archive.
:::
