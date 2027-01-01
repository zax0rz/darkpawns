-- Dark Pawns for Mudlet: the "dp" command.
--
-- The package adds no game commands and no gameplay triggers: Dark Pawns
-- already accepts n/e/s/w/u/d and command abbreviations, and a client alias
-- that shadowed one would change what the game hears. "dp" only manages the
-- package itself and out-of-band GMCP controls (such as MUDcast).

-- One leading "dp live" option: a bare keyword opts in, "keyword on/off"
-- spells the choice explicitly, and the title may follow either form.
-- Returns the remaining title (raw and lower), the choice, and whether
-- the keyword was consumed.
local function consumeLiveOption(rest, restLower, keyword)
  if restLower == keyword then
    return "", "", true, true
  end
  if restLower:sub(1, #keyword + 1) ~= keyword .. " " then
    return rest, restLower, nil, false
  end
  local after = rest:sub(#keyword + 2)
  local afterLower = restLower:sub(#keyword + 2)
  if afterLower == "on" then
    return "", "", true, true
  elseif afterLower == "off" then
    return "", "", false, true
  elseif afterLower:sub(1, 3) == "on " then
    return after:sub(4), afterLower:sub(4), true, true
  elseif afterLower:sub(1, 4) == "off " then
    return after:sub(5), afterLower:sub(5), false, true
  end
  return after, afterLower, true, true
end

-- The options after "dp live": clips and the Discord announcement, in
-- either order and combined. Both default off, and a repeated option's
-- last spelling wins. The title keeps its case from the raw input.
local function parseLiveOptions(rest, restLower)
  local clips, announce = false, false
  while rest ~= "" do
    local nextRest, nextLower, value, used = consumeLiveOption(rest, restLower, "clips")
    if used then
      clips = value
    else
      nextRest, nextLower, value, used = consumeLiveOption(rest, restLower, "discord")
      if not used then
        nextRest, nextLower, value, used = consumeLiveOption(rest, restLower, "announce_discord")
      end
      if not used then
        nextRest, nextLower, value, used = consumeLiveOption(rest, restLower, "announce")
      end
      if not used then
        break
      end
      announce = value
    end
    rest, restLower = nextRest, nextLower
  end
  return rest, clips, announce
end

-- A confirm while pairing or live can never send: the pending review was
-- already consumed by the Pair request or by going live. Say which state
-- refuses it, instead of the generic nothing-to-confirm text (which would
-- send the player to "dp live" only to be refused there too). Prints the
-- refusal and returns true when it applies; sends and arms nothing.
local function refuseConfirmForState()
  if DarkPawns.mudcast.pairing then
    cecho("\n<ansi_white>[ MUDcast ] Pairing already in progress -- nothing was sent.<reset>\n")
    cecho("<ansi_white>[ MUDcast ] Enter the code at the hub, or type <yellow>dp stop<ansi_white> to cancel.<reset>\n")
    return true
  end
  if DarkPawns.mudcast.state == "live" then
    cecho("\n<ansi_white>[ MUDcast ] Already live -- nothing was sent.<reset>\n")
    cecho("<ansi_white>[ MUDcast ] Type <yellow>dp stop<ansi_white> before starting a new stream.<reset>\n")
    return true
  end
  return false
end

function DarkPawns.command(argument)
  local raw = (argument or ""):gsub("^%s+", ""):gsub("%s+$", ""):gsub("%s+", " ")
  local lower = raw:lower()
  if lower == "hide" then
    DarkPawns.ui.hide()
  elseif lower == "show" then
    DarkPawns.ui.build()
  elseif lower == "map" then
    DarkPawns.map.download()
  elseif lower == "clear" then
    -- The game's own clear command sends the terminal's clear-screen codes,
    -- which Mudlet's scrollback window does not act on.
    clearWindow()
  elseif lower == "clear chat" then
    if DarkPawns.ui.chat then
      DarkPawns.ui.chat:clear()
    end
  elseif lower == "tab chat" or lower == "tab room" or lower == "tab gear" then
    local tab = lower:sub(5)
    if DarkPawns.ui and DarkPawns.ui.selectTab then
      DarkPawns.ui.selectTab(tab)
    end
  elseif lower == "share" then
    DarkPawns.mudcast.share("")
  elseif lower:sub(1, 6) == "share " then
    DarkPawns.mudcast.share(raw:sub(7))
  elseif lower == "live" then
    -- Consent step: explain the typed stream and arm title + clips +
    -- Discord announce (both off by default); sends nothing.
    DarkPawns.mudcast.askLive("", false, false)
  elseif lower == "live confirm" then
    if refuseConfirmForState() then
      -- Pairing or live: refused above; nothing sent, nothing armed.
    elseif DarkPawns.mudcast.pending then
      -- Send ONLY the previously reviewed title + clips + Discord choices.
      DarkPawns.mudcast.live(DarkPawns.mudcast.pendingTitle or "", DarkPawns.mudcast.pendingAllowClips == true, DarkPawns.mudcast.pendingAnnounceDiscord == true)
    else
      cecho("\n<ansi_white>[ MUDcast ] Nothing to confirm: no reviewed stream is pending,<reset>\n")
      cecho("<ansi_white>so nothing was sent. Type <yellow>dp live [title]<reset><ansi_white> to review it first.<reset>\n")
      cecho("<ansi_white>For clips, type <yellow>dp live clips [title]<reset><ansi_white>; for a Discord announcement,<reset>\n")
      cecho("<ansi_white>type <yellow>dp live discord [title]<reset><ansi_white>.<reset>\n")
    end
  elseif lower:sub(1, 13) == "live confirm " then
    -- Confirm-with-title sends only when it exactly matches the reviewed
    -- pending title (case preserved from raw). Any change is rejected --
    -- nothing is sent -- and re-previewed for a fresh review.
    local wanted = raw:sub(14)
    if refuseConfirmForState() then
      -- Pairing or live: refused above; nothing sent, nothing armed.
    elseif DarkPawns.mudcast.pending and wanted == (DarkPawns.mudcast.pendingTitle or "") then
      DarkPawns.mudcast.live(wanted, DarkPawns.mudcast.pendingAllowClips == true, DarkPawns.mudcast.pendingAnnounceDiscord == true)
    elseif DarkPawns.mudcast.pending then
      cecho("\n<ansi_white>[ MUDcast ] Title changed since review -- nothing was sent.<reset>\n")
      cecho("<ansi_white>[ MUDcast ] Review the new options, then confirm:<reset>\n")
      DarkPawns.mudcast.askLive(wanted, DarkPawns.mudcast.pendingAllowClips == true, DarkPawns.mudcast.pendingAnnounceDiscord == true)
    else
      cecho("\n<ansi_white>[ MUDcast ] Nothing reviewed yet -- nothing was sent.<reset>\n")
      cecho("<ansi_white>[ MUDcast ] Review these options first, then confirm:<reset>\n")
      DarkPawns.mudcast.askLive(wanted, false, false)
    end
  elseif lower:sub(1, 5) == "live " then
    -- Optional leading clips/discord options (either order, combined);
    -- the rest is the title, case preserved from raw. Both default off.
    local title, clips, announce = parseLiveOptions(raw:sub(6), lower:sub(6))
    DarkPawns.mudcast.askLive(title, clips, announce)
  elseif lower == "mask" then
    if DarkPawns.mudcast.mask == "map" then
      DarkPawns.mudcast.setMask("none")
    else
      DarkPawns.mudcast.setMask("map")
    end
  elseif lower == "blackout" then
    if DarkPawns.mudcast.mask == "blackout" then
      DarkPawns.mudcast.setMask("none")
    else
      DarkPawns.mudcast.setMask("blackout")
    end
  elseif lower == "unmask" then
    DarkPawns.mudcast.setMask("none")
  elseif lower == "panic" then
    DarkPawns.mudcast.panic()
  elseif lower == "clip" then
    DarkPawns.mudcast.clip("")
  elseif lower:sub(1, 5) == "clip " then
    DarkPawns.mudcast.clip(raw:sub(6))
  elseif lower == "stop" then
    DarkPawns.mudcast.stop()
  else
    cecho(string.format("\n<ansi_white>[ Dark Pawns %s ]<reset>\n", DarkPawns.version))
    cecho("  Live reviews send nothing; clips and Discord announce start off.\n")
    -- One dash column for every row, and no printed line over 80 visible
    -- columns: the command field is padded to the longest command.
    local helpRows = {
      { "dp hide", "hide the dock" },
      { "dp show", "bring it back" },
      { "dp clear", "clear the main window" },
      { "dp clear chat", "clear the chat window" },
      { "dp tab <chat|room|gear>", "switch the lower dock tab" },
      { "dp map", "load world map (replaces hand-made)" },
      { "dp share", "grouped sharing choices; sends nothing" },
      { "dp share details", "full sharing explanations; sends nothing" },
      { "dp share gameplay [on|off]", "five gameplay choices on/off together" },
      { "dp share food on|off", "Food and drink (consume alias)" },
      { "dp share reset", "restore sharing defaults" },
      { "dp live [title]", "review a live stream; sends nothing" },
      { "dp live clips [on|off] [title]", "review with clips on/off (bare = on)" },
      { "dp live discord [on|off] [title]", "review Discord announce on/off (bare = on)" },
      { "dp live confirm", "send reviewed options, request pairing code" },
      { "dp mask", "suppress room view/map in the stream" },
      { "dp blackout", "black out everything when live" },
      { "dp unmask", "clear the MUDcast mask" },
      { "dp panic", "purge the delay buffer and black out" },
      { "dp clip [title]", "request a clip; hub ack saves it" },
      { "dp stop", "stop the MUDcast stream" },
    }
    for _, row in ipairs(helpRows) do
      cecho(string.format("  <yellow>%-32s<reset> - %s\n", row[1], row[2]))
    end
    cecho("  Double-click a room on the map to walk there.\n")
  end
end

-- Uninstalling the package removes its scripts but not the windows and
-- handlers they made at runtime; take those down with it.
DarkPawns.on("uninstall", "sysUninstallPackage", function(_, name)
  if name ~= DarkPawns.packageName then
    return
  end
  DarkPawns.ui.hide()
  DarkPawns.offAll()
end)
