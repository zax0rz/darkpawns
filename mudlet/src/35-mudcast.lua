-- Dark Pawns for Mudlet: MUDcast controls.
--
-- Everything here is strictly out-of-band GMCP: the "dp" client aliases send
-- MUDcast.* requests and never send game commands or alter game text.
--
-- Going live is a reviewed two-step flow. "dp live [title]" and
-- "dp live clips [on|off] [title]" only explain the stream and arm the
-- exact options (title, clips on/off, sharing); nothing reaches the server.
-- "dp live confirm" then sends the one MUDcast.Pair GMCP request carrying
-- ONLY those reviewed options, including an explicit allow_clips boolean
-- (false unless clips were opted into at review time, so this package
-- never relies on any server default). A confirm naming different options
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
-- What viewers receive is typed data only (see askLive for the exact
-- preview this package shows). There is NO ordinary line channel: beyond
-- the categories chosen with "dp share" (frozen at review and sent as
-- "sharing", which the server may only narrow), no printed game text is
-- forwarded -- no other player's speech, public channel, party chat,
-- command input or unclassified text.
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
  pendingSharing = nil,
  allowClips = false,
}
local mudcast = DarkPawns.mudcast

-- Sharing preferences: what the player is willing to stream. They are kept
-- apart from consent (changing one never starts a stream) and saved in the
-- profile directory as plain key=value lines, parsed here and never run.
-- Public channels are not offered and always sent as false.
local shareCategories = {
  { key = "combat", values = { "on", "off" }, default = "on",
    about = "hits, misses, wounds, deaths, XP and automatic gold awards" },
  { key = "prompt", values = { "on", "off" }, default = "on",
    about = "your game prompt (vitals and combat condition), never the input line" },
  { key = "equipment", values = { "on", "off" }, default = "on",
    about = "visible equipment" },
  { key = "socials", values = { "on", "off" }, default = "on",
    about = "direct built-in socials only, no server aliases or freeform emotes" },
  { key = "score", values = { "off", "standard", "full" }, default = "standard",
    about = "standard: class, level, combat stats, XP and progress; full adds wealth and clan details" },
  { key = "say", values = { "off", "mine" }, default = "mine",
    about = "mine: your character's room speech, excluding forced commands and server aliases" },
}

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
    socials = p.socials == "on",
    score = p.score,
    say = p.say,
    channels = false,
  }
end

local function echoSharing()
  for _, c in ipairs(shareCategories) do
    cecho(string.format("<ansi_white>    %s: %s -- %s (change: <yellow>dp share %s %s<ansi_white>)<reset>\n",
      c.key, mudcast.sharing[c.key], c.about, c.key, table.concat(c.values, "|")))
  end
end

-- "dp share": show, change or reset the saved preferences. Sends nothing.
function mudcast.share(argument)
  local args = (argument or ""):lower()
  if args == "" then
    cecho("\n<ansi_white>[ MUDcast ] Sharing preferences for your next stream:<reset>\n")
    echoSharing()
    cecho("<ansi_white>    <yellow>dp share reset<ansi_white> restores the defaults.<reset>\n")
    return
  end
  if args == "reset" then
    for _, c in ipairs(shareCategories) do
      mudcast.sharing[c.key] = c.default
    end
  else
    local key, value = args:match("^(%S+) (%S+)$")
    local category = key and shareCategory(key)
    if not category or not allowedValue(category, value) then
      cecho("\n<ansi_white>[ MUDcast ] Not a sharing setting; nothing changed. Type <yellow>dp share<ansi_white> to see the choices.<reset>\n")
      return
    end
    mudcast.sharing[key] = value
  end
  local saved = saveSharing()
  cecho("\n<ansi_white>[ MUDcast ] Sharing preferences updated:<reset>\n")
  echoSharing()
  if not saved then
    cecho("<ansi_white>[ MUDcast ] Could not save them to this profile; they last only until Mudlet or the package reloads.<reset>\n")
  end
  if mudcast.pending then
    mudcast.clearPending()
    cecho("<ansi_white>[ MUDcast ] Your earlier review is cancelled; type <yellow>dp live<ansi_white> to review again.<reset>\n")
  end
  if mudcast.state == "live" or mudcast.pairing then
    cecho("<ansi_white>[ MUDcast ] The stream already requested is NOT changed. Use <yellow>dp blackout<ansi_white> or <yellow>dp stop<ansi_white> now if you need less shared.<reset>\n")
  end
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
    cecho("<ansi_white>[ MUDcast ] The server did NOT confirm a sharing scope. Do not assume your <yellow>dp share<ansi_white> settings were applied; use <yellow>dp blackout<ansi_white> or <yellow>dp stop<ansi_white> if that matters.<reset>\n")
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
  mudcast.pendingSharing = nil
end

-- Step 1 of going live: explain the typed stream honestly and arm the
-- exact options. Sends nothing to the server.
function mudcast.askLive(title, allowClips)
  if mudcast.state == "live" then
    cecho("\n<ansi_white>[ MUDcast ] Already live. Type <yellow>dp stop<ansi_white> before starting a new stream.<reset>\n")
    return
  end
  if mudcast.pairing then
    cecho("\n<ansi_white>[ MUDcast ] Pairing already in progress: enter the code at the hub, or type <yellow>dp stop<ansi_white> to cancel.<reset>\n")
    return
  end
  local clips = allowClips == true
  mudcast.pendingTitle = title or ""
  mudcast.pendingAllowClips = clips
  mudcast.pendingSharing = wireSharing()
  mudcast.pending = true
  cecho("\n<ansi_white>[ MUDcast ] Go live? Nothing has been sent yet.<reset>\n")
  cecho("<ansi_white>[ MUDcast ] If you confirm, the server streams only typed data to the MUDcast hub after its enforced delay (the effective delay is shown once live):<reset>\n")
  cecho("<ansi_white>  Included: a typed room view (room name, description, exits and visible occupants/items as shown to you), Char.Vitals, Char.Status (name, level, race and class only -- no gold), Char.Combat, and Room.Info. The map mask suppresses the room view and Room.Info; blackout suppresses everything.<reset>\n")
  cecho("<ansi_white>  Colour in the room view: only the server's own fixed colour codes -- cyan room name, yellow occupants, green items, reset after every line; the description stays plain. No colour code or other terminal code from the game text itself is streamed.<reset>\n")
  cecho("<ansi_white>  Also requested, with these sharing settings (sent only if you confirm):<reset>\n")
  echoSharing()
  cecho("<ansi_white>  The server may share less than this under its own policy, and reports what it granted when the stream goes live. If no report arrives, this package says so: do not assume these settings were applied. Turning a category off does not remove the room view or typed data listed above.<reset>\n")
  cecho("<ansi_white>  Never requested: other players' speech, public channels (gossip, shout, holler, auction, grats, newbie), tells, whispers, asks, party/group and clan chat, wiznet, mail and notes, freeform emotes, login and passwords, editor and admin text, your command input, any other game text, and every other GMCP package (Comm.Channel.Text, Group.Info, Char.Items, Room.Entities and the rest).<reset>\n")
  cecho("<ansi_white>  This package never asks for party chat and never handles passwords or hub credentials: you approve on the hub site itself.<reset>\n")
  if mudcast.pendingTitle ~= "" then
    cecho(string.format("<ansi_white>[ MUDcast ] Title (sent only if you confirm): %s<reset>\n", escCecho(mudcast.pendingTitle)))
  else
    cecho("<ansi_white>[ MUDcast ] Title (sent only if you confirm): (empty -- the server uses a default from your character name)<reset>\n")
  end
  if clips then
    cecho("<ansi_white>[ MUDcast ] Clips: on -- confirm sends allow_clips:true, so viewers may save clips from the delayed stream.<reset>\n")
  else
    cecho("<ansi_white>[ MUDcast ] Clips: off -- confirm sends allow_clips:false, so viewers cannot save clips from this stream.<reset>\n")
  end
  cecho("<ansi_white>[ MUDcast ] Type <yellow>dp live confirm<reset><ansi_white> to request a pairing code with exactly these options. Changing the title, clips or sharing needs a fresh <yellow>dp live<reset><ansi_white> review first.<reset>\n")
end

-- Step 2 of going live: send the single pairing request carrying ONLY the
-- reviewed options -- the title exactly as typed (case preserved by the
-- caller), the explicit clips boolean and the sharing frozen at review. No
-- delay override, no party-chat flag and never a game command.
function mudcast.live(title, allowClips)
  local clips = allowClips == true
  local sharing = mudcast.pendingSharing
  if not sharing then
    cecho("\n<ansi_white>[ MUDcast ] Nothing reviewed, so nothing was sent. Type <yellow>dp live<ansi_white> first.<reset>\n")
    return
  end
  mudcast.clearPending()
  forgetSharingReport()
  mudcast.pairing = true
  mudcast.allowClips = clips
  cecho(string.format("\n<ansi_white>[ MUDcast ] Requesting pairing code... (clips: %s)<reset>\n", clips and "on" or "off"))
  sendGMCP("MUDcast.Pair " .. yajl.to_string({ title = title or "", allow_clips = clips, sharing = sharing }))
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
