-- Dark Pawns for Mudlet: MUDcast controls.
--
-- Everything here is strictly out-of-band GMCP: the "dp" client aliases send
-- MUDcast.* requests and never send game commands or alter game text.
--
-- Going live is a reviewed two-step flow. "dp live [title]" and
-- "dp live clips [on|off] [title]" only explain the stream and arm the
-- exact options (title, clips on/off); nothing reaches the server.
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
-- preview this package shows). There is NO ordinary line channel: no
-- printed game text of any kind -- public speech included -- no party
-- chat, no player commands and no other unclassified text is forwarded.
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
  allowClips = false,
}
local mudcast = DarkPawns.mudcast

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
  mudcast.pending = true
  cecho("\n<ansi_white>[ MUDcast ] Go live? Nothing has been sent yet.<reset>\n")
  cecho("<ansi_white>[ MUDcast ] If you confirm, the server streams only typed data to the MUDcast hub after its enforced delay (the effective delay is shown once live):<reset>\n")
  cecho("<ansi_white>  Included: a typed room view (room name, description, exits and visible occupants/items as shown to you, without colour codes), Char.Vitals, Char.Status (name, level, race and class only -- no gold), Char.Combat, and Room.Info. The map mask suppresses the room view and Room.Info; blackout suppresses everything.<reset>\n")
  cecho("<ansi_white>  Never streamed: ordinary game text of any kind -- public speech (say, gossip, shout, holler, auction, grats, newbie), tells, whispers, asks, party/group and clan chat, wiznet, mail and notes, prompts, inventory/score/help output, combat prose, and anything you type -- plus every other GMCP package (Comm.Channel.Text, Group.Info, Char.Items, Room.Entities and the rest).<reset>\n")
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
  cecho("<ansi_white>[ MUDcast ] Type <yellow>dp live confirm<reset><ansi_white> to request a pairing code with exactly these options. Changing the title or clips needs a fresh <yellow>dp live<reset><ansi_white> review first.<reset>\n")
end

-- Step 2 of going live: send the single pairing request carrying ONLY the
-- reviewed options -- the title exactly as typed (case preserved by the
-- caller) and the explicit clips boolean. No delay override, no party-chat
-- flag and never a game command.
function mudcast.live(title, allowClips)
  local clips = allowClips == true
  mudcast.clearPending()
  mudcast.pairing = true
  mudcast.allowClips = clips
  cecho(string.format("\n<ansi_white>[ MUDcast ] Requesting pairing code... (clips: %s)<reset>\n", clips and "on" or "off"))
  sendGMCP("MUDcast.Pair " .. yajl.to_string({ title = title or "", allow_clips = clips }))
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

  if mudcast.mask ~= prevMask and mudcast.state == prevState and mudcast.url == prevURL and mudcast.effectiveDelay == prevDelay then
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
