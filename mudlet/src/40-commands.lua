-- Dark Pawns for Mudlet: the "dp" command.
--
-- The package adds no game commands and no gameplay triggers: Dark Pawns
-- already accepts n/e/s/w/u/d and command abbreviations, and a client alias
-- that shadowed one would change what the game hears. "dp" only manages the
-- package itself and out-of-band GMCP controls (such as MUDcast).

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
    -- Consent step: explain the typed stream and arm title + clips (off
    -- by default); sends nothing.
    DarkPawns.mudcast.askLive("", false)
  elseif lower == "live clips" then
    DarkPawns.mudcast.askLive("", true)
  elseif lower:sub(1, 11) == "live clips " then
    -- "live clips " is 11 chars. Bare "clips" opts in; "clips on/off"
    -- spells the same choice explicitly. Title keeps its case from raw.
    local rest = raw:sub(12)
    local restLower = lower:sub(12)
    if restLower == "on" then
      DarkPawns.mudcast.askLive("", true)
    elseif restLower == "off" then
      DarkPawns.mudcast.askLive("", false)
    elseif restLower:sub(1, 3) == "on " then
      DarkPawns.mudcast.askLive(raw:sub(15), true)
    elseif restLower:sub(1, 4) == "off " then
      DarkPawns.mudcast.askLive(raw:sub(16), false)
    else
      DarkPawns.mudcast.askLive(rest, true)
    end
  elseif lower == "live confirm" then
    if DarkPawns.mudcast.pending then
      -- Send ONLY the previously reviewed title + clips choice.
      DarkPawns.mudcast.live(DarkPawns.mudcast.pendingTitle or "", DarkPawns.mudcast.pendingAllowClips == true)
    else
      cecho("\n<ansi_white>[ MUDcast ] Nothing to confirm: no reviewed stream is pending, so nothing was sent. Type <yellow>dp live [title]<reset><ansi_white> (or <yellow>dp live clips [title]<reset><ansi_white> for clips) to review it first.<reset>\n")
    end
  elseif lower:sub(1, 13) == "live confirm " then
    -- Confirm-with-title sends only when it exactly matches the reviewed
    -- pending title (case preserved from raw). Any change is rejected --
    -- nothing is sent -- and re-previewed for a fresh review.
    local wanted = raw:sub(14)
    if DarkPawns.mudcast.pending and wanted == (DarkPawns.mudcast.pendingTitle or "") then
      DarkPawns.mudcast.live(wanted, DarkPawns.mudcast.pendingAllowClips == true)
    elseif DarkPawns.mudcast.pending then
      cecho("\n<ansi_white>[ MUDcast ] Title changed since review -- nothing was sent. Review the new options, then confirm:<reset>\n")
      DarkPawns.mudcast.askLive(wanted, DarkPawns.mudcast.pendingAllowClips == true)
    else
      cecho("\n<ansi_white>[ MUDcast ] Nothing reviewed yet -- nothing was sent. Review these options first, then confirm:<reset>\n")
      DarkPawns.mudcast.askLive(wanted, false)
    end
  elseif lower:sub(1, 5) == "live " then
    DarkPawns.mudcast.askLive(raw:sub(6), false)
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
    cecho("  <yellow>dp hide<reset>   - hide the dock\n")
    cecho("  <yellow>dp show<reset>   - bring it back\n")
    cecho("  <yellow>dp clear<reset>  - clear the main window (the game's clear can't in Mudlet)\n")
    cecho("  <yellow>dp clear chat<reset> - clear the chat window\n")
    cecho("  <yellow>dp tab <chat|room|gear><reset> - switch the lower dock tab\n")
    cecho("  <yellow>dp map<reset>    - load the world map (replaces this profile's map)\n")
    cecho("  <yellow>dp share<reset>  - see or change what a MUDcast stream may include (sends nothing)\n")
    cecho("  <yellow>dp live [title]<reset> - review typed MUDcast streaming, title and clips (sends nothing; clips off)\n")
    cecho("  <yellow>dp live clips [on|off] [title]<reset> - review with clips on/off (bare clips = on; sends nothing)\n")
    cecho("  <yellow>dp live confirm<reset> - send only the reviewed title, clips and sharing choices, request a pairing code (GMCP only)\n")
    cecho("  <yellow>dp mask<reset>   - suppress room view and map data in the MUDcast stream\n")
    cecho("  <yellow>dp blackout<reset> - black out everything in the MUDcast stream\n")
    cecho("  <yellow>dp unmask<reset> - clear the MUDcast mask\n")
    cecho("  <yellow>dp panic<reset>  - purge MUDcast delay buffer and black out\n")
    cecho("  <yellow>dp clip [title]<reset> - request a MUDcast clip (saved only if the hub acks)\n")
    cecho("  <yellow>dp stop<reset>   - stop the MUDcast stream\n")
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
