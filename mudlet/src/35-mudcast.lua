-- Dark Pawns for Mudlet: MUDcast controls.
--
-- Everything here is strictly out-of-band GMCP: the "dp" client aliases send
-- MUDcast.* requests and never send game commands or alter game text.
--
-- Going live is a reviewed two-step flow. "dp live [title]",
-- "dp live clips [on|off] [title]" and "dp live discord [on|off] [title]"
-- (clips and discord combine, in either order) only explain the stream
-- and arm the exact options (title, clips on/off, Discord announcement
-- on/off, sharing); nothing reaches the server.
-- "dp live confirm" then sends the one MUDcast.Pair GMCP request carrying
-- ONLY those reviewed options, including explicit allow_clips and
-- announce_discord booleans (each false unless opted into at review
-- time, so this package never relies on any server default). The Discord
-- choice is for this one stream only: it is never saved, and a plain
-- "dp live" always previews it off. A confirm naming different options
-- than the ones reviewed is rejected and re-previewed, never sent; a
-- confirm with nothing pending is rejected outright. The server completes
-- RFC 8628 device pairing with the hub and sends this client only the
-- public user code and verification URI -- never a device code, access
-- token, password or any other credential. The code and link are validated
-- before display, and the player still visits the hub and enters the code
-- there. Verified against pkg/session/mudcast.go (message shapes),
-- pkg/session/gmcp.go (HandleGMCP dispatch) and the strictly typed capture
-- in pkg/session/mudcast_capture.go + forwardMUDcastGMCP.
--
-- What viewers receive is typed data only (see askLive for the concise
-- plain-language preview this package shows). There is NO ordinary line
-- channel: beyond the categories chosen with "dp share" (frozen at review
-- and sent as "sharing", which the server may only narrow), no printed
-- game text is forwarded -- no other player's speech, public channel,
-- party chat, command input or unclassified text.
-- Five of those categories start off and have to be asked for by name
-- ("dp share inventory on", and the same for consume, movement, trade and
-- autoloot, or all five at once with "dp share gameplay"): they are newer
-- than the rest, so a player who never heard of them never asks for them,
-- and the server must allow each one too. The server names an item only
-- by its world name, never by a name a player gave it, and sends nothing
-- about it but that name. Equipment is the one named-item lane that sends
-- more: a named item keeps the glow tag the player sees after its name --
-- (blue glow), (yellow glow) or (glowing) -- while an unseen or
-- unnameable item is "Something." with no tag. The full bounds for every
-- category live in "dp share details"; the concise views point there.
-- The room view carries colour, but only the server's own fixed codes for
-- the room name, occupants and items (askLive states them); every code in
-- the game text itself is stripped before it can reach the stream.
-- This package never sends include_party_chat or a delay override.

DarkPawns.mudcast = DarkPawns.mudcast or {
  state = "stopped",
  mask = "none",
  url = "",
  effectiveDelay = 0,
  pairing = false,
  pending = false,
  pendingTitle = nil,
  pendingAllowClips = false,
  pendingAnnounceDiscord = false,
  pendingSharing = nil,
  allowClips = false,
  announceDiscord = false,
}
local mudcast = DarkPawns.mudcast

-- Sharing preferences: what the player is willing to stream. They are kept
-- apart from consent (changing one never starts a stream) and saved in the
-- profile directory as plain key=value lines, parsed here and never run.
-- Public channels are not offered and always sent as false.
-- Five categories, inventory and the four everyday ones (consume, movement,
-- trade, autoloot), have the default off: they were added after the others,
-- and nobody agreed to them by not saying anything. An everyday line is
-- typed from the game's own state at the moment of the act, never read from
-- what the game printed, and sends less than the player's own screen shows
-- (not what a mouthful did, not a door's name, not prices or the purse, not
-- coins or whose corpse).
-- Printed detail rows fit 80 columns: "about" is line 1, the optional
-- "more" an indented continuation, then the change command. Split a long
-- "about" across about/more rather than shortening it, so no qualifier is
-- lost. The concise views use "label" only; "food" is a friendlier alias
-- for the consume choice and always reports back under its real key.
local shareCategories = {
  { key = "combat", label = "Combat", values = { "on", "off" }, default = "on",
    about = "hits, misses, wounds, deaths, XP and automatic gold awards" },
  { key = "prompt", label = "Prompt", values = { "on", "off" }, default = "on",
    about = "your game prompt (vitals and combat condition),",
    more = "never the input line" },
  { key = "equipment", label = "Equipment", values = { "on", "off" }, default = "on",
    about = "visible equipment, glow tags you see on it, if any",
    more = "(blue glow), (yellow glow), (glowing) after a named item's name" },
  { key = "inventory", label = "Inventory", values = { "off", "on" }, default = "off",
    about = "items you carry when you type inventory, game names only",
    more = "never their contents, weight or anything written on them" },
  { key = "consume", label = "Food and drink", values = { "off", "on" }, default = "off", alias = "food",
    about = "that you ate, tasted, drank or sipped, by item game name",
    more = "never what it held or what it did to you" },
  { key = "movement", label = "Movement", values = { "off", "on" }, default = "off",
    about = "a typed move that did not happen, door state by direction",
    more = "no way, need a boat, too exhausted; never a door's name" },
  { key = "trade", label = "Trade", values = { "off", "on" }, default = "off",
    about = "what you buy and what a shop lists, by game name",
    more = "never prices, your purse or the shopkeeper's words" },
  { key = "autoloot", label = "Auto-loot", values = { "off", "on" }, default = "off",
    about = "items your auto-loot takes after a kill, by game name",
    more = "never coins or whose corpse" },
  { key = "socials", label = "Socials", values = { "on", "off" }, default = "on",
    about = "direct built-in socials only,",
    more = "no server aliases or freeform emotes" },
  { key = "score", label = "Score", values = { "standard", "off", "full" }, default = "standard",
    about = "standard: class, level, combat stats, XP and progress;",
    more = "full adds wealth and clan details" },
  { key = "say", label = "Own speech", values = { "mine", "off" }, default = "mine",
    about = "mine: your character's room speech,",
    more = "excluding forced commands and server aliases" },
}

-- The five extra gameplay choices, in the order "dp share gameplay"
-- lists them. Setting them together never touches any other choice.
local gameplayKeys = { "inventory", "consume", "movement", "trade", "autoloot" }
local shareAliases = { food = "consume" }

local function shareCategory(key)
  for _, c in ipairs(shareCategories) do
    if c.key == key then
      return c
    end
  end
end

local function allowedValue(category, value)
  for _, v in ipairs(category.values) do
    if v == value then
      return true
    end
  end
  return false
end

local function sharePath()
  return getMudletHomeDir() .. "/darkpawns-mudcast-share.txt"
end

-- A missing file or key means the default. A value this package does not
-- recognise means off, so a damaged value can never widen what is shared.
local function loadSharing()
  local prefs = {}
  for _, c in ipairs(shareCategories) do
    prefs[c.key] = c.default
  end
  local file = io.open(sharePath(), "r")
  if file then
    for line in file:lines() do
      local key, value = line:match("^([%a]+)=([%a]*)%s*$")
      local category = key and shareCategory(key)
      if category then
        prefs[key] = allowedValue(category, value) and value or "off"
      end
    end
    file:close()
  end
  return prefs
end

local function saveSharing()
  local file = io.open(sharePath(), "w")
  if not file then
    return false
  end
  local ok = true
  for _, c in ipairs(shareCategories) do
    ok = file:write(c.key, "=", mudcast.sharing[c.key], "\n") and ok
  end
  return file:close() and ok and true or false
end

mudcast.sharing = loadSharing()

-- A fresh table in the wire shape, so a reviewed copy cannot change later.
local function wireSharing()
  local p = mudcast.sharing
  return {
    combat = p.combat == "on",
    prompt = p.prompt == "on",
    equipment = p.equipment == "on",
    inventory = p.inventory == "on",
    consume = p.consume == "on",
    movement = p.movement == "on",
    trade = p.trade == "on",
    autoloot = p.autoloot == "on",
    socials = p.socials == "on",
    score = p.score,
    say = p.say,
    channels = false,
  }
end

-- One plain line, no leading blank line unless asked for. Every concise
-- and review line goes through here so the prefix and width stay uniform.
local function echoLine(text, leadingBlank)
  cecho((leadingBlank and "\n" or "") .. "<ansi_white>" .. text .. "<reset>\n")
end

local function showValue(key)
  return (mudcast.sharing[key] or ""):upper()
end

-- The full explanations, kept verbatim for "dp share details". Splitting
-- a long "about" across about/more keeps every qualifier at 80 columns.
local function echoSharingDetails()
  for _, c in ipairs(shareCategories) do
    cecho(string.format("<ansi_white>    %s: %s -- %s<reset>\n",
      c.key, mudcast.sharing[c.key], c.about))
    if c.more then
      cecho(string.format("<ansi_white>      %s<reset>\n", c.more))
    end
    local change = "dp share " .. c.key .. " " .. table.concat(c.values, "|")
    if c.alias then
      change = change .. " (dp share " .. c.alias .. " " .. table.concat(c.values, "|") .. ")"
    end
    cecho(string.format("<ansi_white>      change: <yellow>%s<ansi_white><reset>\n", change))
  end
end

-- Grouped actual states in four short lines: the everyday choices, the
-- five gameplay extras, then score and own speech on their own line so
-- a gameplay change can never be mistaken for changing them.
local function echoSharingConcise()
  echoLine(string.format("[MUDcast] Combat %s, Prompt %s, Equipment %s, Socials %s.",
    showValue("combat"), showValue("prompt"), showValue("equipment"), showValue("socials")))
  echoLine(string.format("[MUDcast] Gameplay: Inventory %s, Food and drink %s.",
    showValue("inventory"), showValue("consume")))
  echoLine(string.format("[MUDcast] Movement %s, Trade %s, Auto-loot %s.",
    showValue("movement"), showValue("trade"), showValue("autoloot")))
  echoLine(string.format("[MUDcast] Score %s. Own speech %s.",
    showValue("score"), showValue("say")))
end

-- The one specific line a single change prints, e.g.
-- "[MUDcast] Food and drink (consume): ON for next stream."
local function echoShareChange(category, leadingBlank)
  echoLine(string.format("[MUDcast] %s (%s): %s for next stream.",
    category.label, category.key, showValue(category.key)), leadingBlank)
end

-- Warnings every saved change still owes: a failed save, a cancelled
-- pending review, and a requested stream left unchanged. Viewing (bare
-- "dp share" or "dp share details") owes none of these and sends none.
local function afterShareChange(saved)
  if not saved then
    echoLine("[MUDcast] Could not save them to this profile; they last only")
    echoLine("[MUDcast] until Mudlet or the package reloads.")
  end
  if mudcast.pending then
    mudcast.clearPending()
    echoLine("[MUDcast] Your earlier review is cancelled. Type dp live to review again.")
  end
  if mudcast.state == "live" or mudcast.pairing then
    echoLine("[MUDcast] The stream already requested is NOT changed.")
    echoLine("[MUDcast] Use dp blackout or dp stop now if you need less shared.")
  end
end

local function refuseShare()
  echoLine("[MUDcast] Not a sharing setting; nothing changed.", true)
  echoLine("[MUDcast] Type dp share to see choices, or dp share details for help.")
end

-- "dp share": show, change or reset the saved preferences. Sends nothing
-- and never sends game commands; only saved changes cancel a pending
-- review. Bare and "details" only look. A single change, "gameplay"
-- (all five extras, bare means on) and "reset" save, then report.
function mudcast.share(argument)
  local args = ((argument or ""):lower()):gsub("^%s+", ""):gsub("%s+$", "")
  if args == "" then
    echoLine("[MUDcast] Sharing for your next stream:", true)
    echoSharingConcise()
    echoLine("[MUDcast] Type dp share details for full explanations.")
    return
  end
  if args == "details" then
    echoLine("[MUDcast] Sharing choices in detail:", true)
    echoSharingDetails()
    echoLine("[MUDcast] Type dp share reset to restore the defaults.")
    return
  end
  if args == "reset" then
    for _, c in ipairs(shareCategories) do
      mudcast.sharing[c.key] = c.default
    end
    local saved = saveSharing()
    echoLine("[MUDcast] Sharing reset to defaults for next stream.", true)
    afterShareChange(saved)
    return
  end
  if args == "gameplay" or args == "gameplay on" or args == "gameplay off" then
    local value = (args == "gameplay off") and "off" or "on"
    for _, key in ipairs(gameplayKeys) do
      mudcast.sharing[key] = value
    end
    local saved = saveSharing()
    echoLine("[MUDcast] Gameplay choices for next stream:", true)
    for _, key in ipairs(gameplayKeys) do
      echoShareChange(shareCategory(key))
    end
    echoLine("[MUDcast] Other choices unchanged.")
    afterShareChange(saved)
    return
  end
  local key, value = args:match("^(%S+) (%S+)$")
  local canonical = key and (shareAliases[key] or key)
  local category = canonical and shareCategory(canonical)
  if not category or not allowedValue(category, value) then
    refuseShare()
    return
  end
  mudcast.sharing[canonical] = value
  local saved = saveSharing()
  echoShareChange(category, true)
  afterShareChange(saved)
end

-- Mudlet merges GMCP tables, so a "sharing" report left in the cache would
-- still be there on a later Status that carries none. It is removed once
-- read, before each Pair and on a new connection.
local function forgetSharingReport()
  local status = gmcp.MUDcast and gmcp.MUDcast.Status
  if type(status) == "table" then
    status.sharing = nil
  end
end

-- Print the sharing the server says it granted. Only known values are shown;
-- a missing or unrecognised one is "not reported", never assumed.
local function echoGranted(granted)
  if type(granted) ~= "table" then
    cecho("<ansi_white>[ MUDcast ] The server did NOT confirm a sharing scope.<reset>\n")
    cecho("<ansi_white>[ MUDcast ] Do not assume your <yellow>dp share<ansi_white> settings were applied;<reset>\n")
    cecho("<ansi_white>[ MUDcast ] use <yellow>dp blackout<ansi_white> or <yellow>dp stop<ansi_white> if that matters.<reset>\n")
    return
  end
  cecho("<ansi_white>[ MUDcast ] Sharing granted by the server for this stream:<reset>\n")
  local function show(key, value)
    cecho(string.format("<ansi_white>    granted %s: %s<reset>\n", key, value))
  end
  for _, c in ipairs(shareCategories) do
    local value = granted[c.key]
    if value == true then
      value = "on"
    elseif value == false then
      value = "off"
    end
    local known = allowedValue(c, value) or (c.key == "say" and value == "everyone")
    show(c.key, known and value or "not reported")
  end
  local channels = granted.channels
  show("public channels", channels == true and "on" or channels == false and "off" or "not reported")
end

-- Hub/server strings are untrusted display text. cecho acts on <...> tags,
-- and newlines or control characters would forge extra notices, so strip
-- them before anything server-supplied is echoed.
local function escCecho(s)
  return tostring(s or ""):gsub("[<>%c]", "")
end

-- Forget any reviewed-but-unsent go-live options.
function mudcast.clearPending()
  mudcast.pending = false
  mudcast.pendingTitle = nil
  mudcast.pendingAllowClips = false
  mudcast.pendingAnnounceDiscord = false
  mudcast.pendingSharing = nil
end

-- Step 1 of going live: explain the stream honestly in plain language
-- (no wire names, no change-command dump), arm the exact options, and
-- point to "dp share details" for the full bounds. Every printed line
-- fits 80 columns. Sends nothing to the server.
function mudcast.askLive(title, allowClips, announceDiscord)
  if mudcast.state == "live" then
    echoLine("[MUDcast] Already live. Type dp stop before starting a new stream.", true)
    return
  end
  if mudcast.pairing then
    echoLine("[MUDcast] Pairing already in progress: enter the code at the hub, or", true)
    echoLine("[MUDcast] type dp stop to cancel.")
    return
  end
  local clips = allowClips == true
  local announce = announceDiscord == true
  -- Arm exactly the title the preview shows. The preview must strip
  -- <> and controls (cecho would act on them), so strip here, at arming
  -- time: a title such as "a<b>c" previews, confirms and sends as "abc",
  -- never as the raw typed string the player never saw approved.
  mudcast.pendingTitle = escCecho(title or "")
  mudcast.pendingAllowClips = clips
  mudcast.pendingAnnounceDiscord = announce
  mudcast.pendingSharing = wireSharing()
  mudcast.pending = true
  echoLine("[MUDcast] Go live? Nothing has been sent yet.", true)
  if mudcast.pendingTitle ~= "" then
    -- A title of any length stays exact and inside 80 columns.
    local rest = escCecho(mudcast.pendingTitle)
    local first = true
    while true do
      local prefix = first and "[MUDcast] Title: " or "[MUDcast] "
      local budget = 80 - #prefix
      if #rest <= budget then
        echoLine(prefix .. rest)
        break
      end
      local chunk = rest:sub(1, budget)
      local space = chunk:match("^.*()%s")
      if space and space > 2 then
        echoLine(prefix .. rest:sub(1, space - 1))
        rest = rest:sub(space + 1)
      else
        echoLine(prefix .. chunk)
        rest = rest:sub(budget + 1)
      end
      first = false
    end
  else
    echoLine("[MUDcast] Title: (none) -- the server will use a default")
    echoLine("[MUDcast] from your character name.")
  end
  echoLine("[MUDcast] If you confirm, viewers see this only after the enforced")
  echoLine("[MUDcast] delay (shown once live): the room as shown to you, your")
  echoLine("[MUDcast] health, mana and movement, your name, level, race and class,")
  echoLine("[MUDcast] your combat condition, and room information.")
  echoLine("[MUDcast] Room colours are the server's fixed colours only. No game")
  echoLine("[MUDcast] text colours or codes are streamed. dp mask hides the room")
  echoLine("[MUDcast] view; dp blackout hides everything.")
  echoLine("[MUDcast] The server may share less than this. When live, we will")
  echoLine("[MUDcast] show what it actually granted. If no report arrives, do")
  echoLine("[MUDcast] not assume your choices were applied. Turning a choice off")
  echoLine("[MUDcast] does not remove the room view or basics above.")
  echoLine("[MUDcast] Sharing choices for this stream:")
  echoSharingConcise()
  if mudcast.sharing.score == "full" then
    echoLine("[MUDcast] Score FULL also lets viewers see wealth and clan details.")
  elseif mudcast.sharing.score == "standard" then
    echoLine("[MUDcast] Score STANDARD: viewers see class, level, combat stats, XP and")
    echoLine("[MUDcast] progress. FULL would also show wealth and clan details.")
  else
    echoLine("[MUDcast] Score OFF: viewers cannot see your score.")
  end
  if mudcast.sharing.say == "mine" then
    echoLine("[MUDcast] Own speech MINE: viewers see what your character says aloud.")
  else
    echoLine("[MUDcast] Own speech OFF: viewers cannot see your room speech.")
  end
  if mudcast.sharing.equipment == "on" then
    echoLine("[MUDcast] Equipment may show a glow tag you can see on a named item.")
  end
  if mudcast.sharing.inventory == "on" or mudcast.sharing.consume == "on"
    or mudcast.sharing.trade == "on" or mudcast.sharing.autoloot == "on" then
    echoLine("[MUDcast] Item choices share game names only, never contents or prices.")
  end
  echoLine("[MUDcast] Never included: anyone else's speech, public channels, tells,")
  echoLine("[MUDcast] replies, whispers, asks, party, clan or quest chat, wiznet, mail")
  echoLine("[MUDcast] and notes, freeform emotes and thoughts, logins, passwords,")
  echoLine("[MUDcast] character creation, editor and admin text, snoop feeds, your")
  echoLine("[MUDcast] typed commands, any other game text, switched-body output, or")
  echoLine("[MUDcast] any other data.")
  if clips then
    echoLine("[MUDcast] Clips: ON -- viewers may save clips from the delayed stream.")
  else
    echoLine("[MUDcast] Clips: OFF -- viewers cannot save clips from this stream.")
  end
  if announce then
    echoLine("[MUDcast] Discord announcement: ON, this stream only, not saved. If the")
    echoLine("[MUDcast] server operator has enabled announcements, it may post your")
    echoLine("[MUDcast] character name and watch link when watchable -- never your")
    echoLine("[MUDcast] title, a room, or anything from the stream.")
  else
    echoLine("[MUDcast] Discord announcement: OFF -- this stream is never announced.")
  end
  echoLine("[MUDcast] No passwords or hub credentials are asked for. You approve on")
  echoLine("[MUDcast] the hub website itself, never in this package.")
  echoLine("[MUDcast] Type dp share details for full explanations.")
  echoLine("[MUDcast] Type dp live confirm for a pairing code with exactly these")
  echoLine("[MUDcast] choices. Changing anything needs a fresh dp live review.")
end

-- Step 2 of going live: send the single pairing request carrying ONLY the
-- reviewed options -- the title exactly as previewed and armed in step 1
-- (case preserved; <> and controls already stripped there, so the sent
-- title is the approved one), the explicit clips and Discord-announce
-- booleans and the sharing frozen at review. No delay override, no
-- party-chat flag and never a game command.
function mudcast.live(title, allowClips, announceDiscord)
  local clips = allowClips == true
  local announce = announceDiscord == true
  local sharing = mudcast.pendingSharing
  if not sharing then
    cecho("\n<ansi_white>[ MUDcast ] Nothing reviewed, so nothing was sent. Type <yellow>dp live<ansi_white> first.<reset>\n")
    return
  end
  mudcast.clearPending()
  forgetSharingReport()
  mudcast.pairing = true
  mudcast.allowClips = clips
  mudcast.announceDiscord = announce
  cecho(string.format("\n<ansi_white>[MUDcast] Requesting pairing code... (clips: %s, Discord announce: %s)<reset>\n", clips and "on" or "off", announce and "on" or "off"))
  sendGMCP("MUDcast.Pair " .. yajl.to_string({ title = title or "", allow_clips = clips, announce_discord = announce, sharing = sharing }))
end

-- Named setMask so it does not collide with the mudcast.mask state string.
function mudcast.setMask(mode)
  sendGMCP("MUDcast.Mask " .. yajl.to_string({ mode = mode }))
end

function mudcast.panic()
  sendGMCP("MUDcast.Panic {}")
  cecho("\n<ansi_white>[ MUDcast ] PANIC sent -- purging unpublished delay buffer and blacking out stream.<reset>\n")
end

-- Requesting a clip promises nothing: the server emits a marker and the
-- hub acknowledges with MUDcast.ClipCreated, and only that acknowledgement
-- (see onClipCreated) may be shown as saved.
function mudcast.clip(title)
  sendGMCP("MUDcast.Clip " .. yajl.to_string({ title = title or "" }))
  if mudcast.allowClips == true then
    cecho("\n<ansi_white>[ MUDcast ] Clip requested -- it is saved only if the hub acknowledges it (watch for an acknowledgement line with its link).<reset>\n")
  else
    cecho("\n<ansi_white>[ MUDcast ] Clip requested -- clips are off for this stream, so the hub may not retain it; it counts as saved only if an acknowledgement with its link arrives.<reset>\n")
  end
end

function mudcast.stop()
  mudcast.pairing = false
  mudcast.allowClips = false
  mudcast.announceDiscord = false
  mudcast.clearPending()
  sendGMCP("MUDcast.Stop {}")
end

-- A user code is short public text (the server's test hub uses e.g.
-- "DARK-1234"). Anything with whitespace, controls, brackets or a slash
-- is not a code this package will display or act on.
local function validPairCode(code)
  return type(code) == "string" and #code >= 1 and #code <= 64
    and code:match("^[%w%-%.]+$") ~= nil
end

-- The verification link must be a plain https URL (http only for a local
-- development hub). Userinfo is rejected because "https://trusted@host"
-- disguises the real host. The host is not pinned to one domain: hub URLs
-- are server-configured and servers may self-host, so the player must
-- still read the domain before entering anything -- the shape check here
-- only stops non-https links, disguised hosts and display injection.
local function validVerifyURL(url)
  if type(url) ~= "string" or #url == 0 or #url > 512 then
    return false
  end
  if url:find("[%s<>\"'\\]") or url:find("%c") then
    return false
  end
  local scheme, authority = url:match("^([%a][%w+.-]*)://([^/%?]+)")
  if not scheme or not authority or authority:find("@", 1, true) then
    return false
  end
  local host = authority
  local colon = authority:find(":", 1, true)
  if colon then
    host = authority:sub(1, colon - 1)
    if not authority:sub(colon + 1):match("^%d+$") then
      return false
    end
  end
  if host == "" or host:sub(1, 1) == "." or host:sub(-1) == "." or host:find("..", 1, true) then
    return false
  end
  scheme = scheme:lower()
  if scheme == "https" then
    return host == "localhost" or host:find(".", 1, true) ~= nil
  elseif scheme == "http" then
    return host == "localhost" or host == "127.0.0.1"
  end
  return false
end

function mudcast.onPairCode()
  local msg = gmcp.MUDcast and gmcp.MUDcast.PairCode
  if type(msg) ~= "table" then
    return
  end
  -- msg.verify_url_complete is deliberately never read or shown: it
  -- repeats the code in the query string. The base URL and the code are
  -- shown separately, as the server sends them (code, verify_url,
  -- expires_in in pkg/session/mudcast.go).
  local code = msg.code
  if not validPairCode(code) then
    mudcast.pairing = false
    mudcast.clearPending()
    cecho("\n<ansi_white>[ MUDcast ] Pairing code rejected (unexpected format); nothing was shown. Type <yellow>dp stop<ansi_white> and <yellow>dp live<reset><ansi_white> to try again.<reset>\n")
    return
  end
  mudcast.pairing = true
  -- The server sends expires_in; expires_in_sec is also accepted so an
  -- older hub fixture shape still displays.
  local expires = tonumber(msg.expires_in_sec or msg.expires_in) or 0
  local shownCode = escCecho(code)
  if not validVerifyURL(msg.verify_url) then
    cecho(string.format("\n<ansi_white>[ MUDcast ] Pairing code: <yellow>%s<ansi_white>\n", shownCode))
    cecho("<ansi_white>[ MUDcast ] Pairing link withheld (unexpected address). Open the MUDcast hub site directly, check the domain, and enter the code there.<reset>\n")
    if expires > 0 then
      cecho(string.format("<ansi_white>[ MUDcast ] Code expires in %ds.<reset>\n", math.floor(expires)))
    end
    return
  end
  local url = escCecho(msg.verify_url)
  if expires > 0 then
    cecho(string.format(
      "\n<ansi_white>[ MUDcast ] Pairing code: <yellow>%s<ansi_white>\n" ..
      "[ MUDcast ] Visit %s and enter %s -- expires in %ds<reset>\n",
      shownCode, url, shownCode, math.floor(expires)))
  else
    cecho(string.format(
      "\n<ansi_white>[ MUDcast ] Pairing code: <yellow>%s<ansi_white>\n" ..
      "[ MUDcast ] Visit %s and enter %s<reset>\n",
      shownCode, url, shownCode))
  end
end

function mudcast.onStatus()
  local msg = gmcp.MUDcast and gmcp.MUDcast.Status
  if type(msg) ~= "table" then
    return
  end
  -- Taken from this message only; see forgetSharingReport.
  local granted = msg.sharing
  forgetSharingReport()
  local prevState = mudcast.state
  local prevMask = mudcast.mask
  local prevURL = mudcast.url
  local prevDelay = mudcast.effectiveDelay

  if msg.state ~= nil then
    mudcast.state = tostring(msg.state)
  end
  if msg.mask ~= nil then
    mudcast.mask = tostring(msg.mask)
  end
  if msg.url ~= nil then
    mudcast.url = tostring(msg.url)
  end
  if msg.effective_delay_sec ~= nil then
    mudcast.effectiveDelay = tonumber(msg.effective_delay_sec) or 0
  end

  if mudcast.state == "stopped" or mudcast.state == "ended" then
    mudcast.url = ""
    mudcast.mask = "none"
    mudcast.effectiveDelay = 0
    mudcast.allowClips = false
    mudcast.announceDiscord = false
  end

  if mudcast.state == "live" or mudcast.state == "stopped" or mudcast.state == "ended" then
    mudcast.pairing = false
    mudcast.clearPending()
  end

  -- A new LIVE is a transition into live, or any status carrying a report.
  -- Later mask updates carry none and say nothing about sharing.
  local newLive = mudcast.state == "live" and (prevState ~= "live" or granted ~= nil)

  if not newLive and mudcast.mask ~= prevMask and mudcast.state == prevState and mudcast.url == prevURL and mudcast.effectiveDelay == prevDelay then
    cecho(string.format("\n<ansi_white>[ MUDcast ] Mask: %s<reset>\n", escCecho(mudcast.mask)))
  elseif mudcast.state == "stopped" or mudcast.state == "ended" then
    cecho("\n<ansi_white>[ MUDcast ] Stream stopped.<reset>\n")
  elseif mudcast.state == "live" then
    local delay = math.floor(tonumber(mudcast.effectiveDelay) or 0)
    local suffix = (mudcast.url ~= "") and (" — " .. escCecho(mudcast.url)) or ""
    cecho(string.format("\n<ansi_white>[ MUDcast ] ● LIVE (%ds delay)%s<reset>\n", delay, suffix))
    if mudcast.mask ~= "none" and mudcast.mask ~= "" and mudcast.mask ~= prevMask then
      cecho(string.format("<ansi_white>[ MUDcast ] Mask: %s<reset>\n", escCecho(mudcast.mask)))
    end
    if newLive then
      echoGranted(granted)
    end
  elseif mudcast.state ~= "" then
    local suffix = (mudcast.url ~= "") and (" — " .. escCecho(mudcast.url)) or ""
    cecho(string.format("\n<ansi_white>[ MUDcast ] %s%s<reset>\n", escCecho(mudcast.state), suffix))
  end
end

function mudcast.onClipCreated()
  local msg = gmcp.MUDcast and gmcp.MUDcast.ClipCreated
  if type(msg) ~= "table" then
    return
  end
  local url = escCecho(msg.url)
  if url == "" then
    return
  end
  cecho(string.format("\n<ansi_white>[ MUDcast ] Clip saved: %s<reset>\n", url))
end

function mudcast.onError()
  -- Any error ends a pending confirmation/pairing locally. It does not by
  -- itself stop a live stream: mask/panic/clip failures are reported by
  -- the server while the stream stays live, and only Status changes state.
  mudcast.pairing = false
  mudcast.clearPending()
  local msg = gmcp.MUDcast and gmcp.MUDcast.Error
  if type(msg) ~= "table" then
    return
  end
  local text = escCecho(msg.message or msg.code or "unknown error")
  cecho(string.format("\n<ansi_white>[ MUDcast ] Error: %s<reset>\n", text))
end

-- A disconnect ends any server-side stream and a reconnect starts a fresh
-- session, so reviewed-but-unsent options, pairing and live state from the
-- previous connection must never carry over to be confirmed against a new
-- one. Reset silently; the next Status resyncs display state.
function mudcast.onConnection()
  forgetSharingReport()
  mudcast.clearPending()
  mudcast.pairing = false
  mudcast.allowClips = false
  mudcast.announceDiscord = false
  mudcast.state = "stopped"
  mudcast.mask = "none"
  mudcast.url = ""
  mudcast.effectiveDelay = 0
end

DarkPawns.on("mudcast.paircode", "gmcp.MUDcast.PairCode", mudcast.onPairCode)
DarkPawns.on("mudcast.status", "gmcp.MUDcast.Status", mudcast.onStatus)
DarkPawns.on("mudcast.clipcreated", "gmcp.MUDcast.ClipCreated", mudcast.onClipCreated)
DarkPawns.on("mudcast.error", "gmcp.MUDcast.Error", mudcast.onError)
DarkPawns.on("mudcast.connected", "sysConnectionEvent", mudcast.onConnection)
DarkPawns.on("mudcast.disconnected", "sysDisconnectionEvent", mudcast.onConnection)
-- Alias spelling used by some Mudlet versions; registering a name that
-- never fires is harmless, missing the reset on a real disconnect is not.
DarkPawns.on("mudcast.disconnect", "sysDisconnectEvent", mudcast.onConnection)
