-- Dark Pawns for Mudlet: the dock.
--
-- The dock is the website's /play page brought into Mudlet: a Paper-Deep
-- chassis around the game's dark canvas. The chassis carries the lockup (the
-- site header's own, as a picture), the character
-- line, and the gauges; the map and the chat window are game surfaces, so they
-- keep the dark canvas, like the terminal on the site.
--
-- Colours are DESIGN.md tokens only. The gauges carry their numbers as ink
-- text on paper beside a thin bar, so no reading depends on colour and every
-- piece of text clears WCAG AA contrast.

-- A dock belongs to one package version. Mudlet upgrades a package inside
-- the running profile, so the new version loads into the Lua state that
-- still holds the old version's dock (hidden by its uninstall). Reusing it
-- would show the old dock again; instead the new version starts a fresh
-- table and gives its widgets names of its own.
if DarkPawns.ui and DarkPawns.ui.version ~= DarkPawns.version then
  if DarkPawns.ui.hide then
    DarkPawns.ui.hide()
  end
  DarkPawns.ui = nil
end
DarkPawns.ui = DarkPawns.ui or { version = DarkPawns.version }
local ui = DarkPawns.ui

-- A widget name unique to this version.
local function id(name)
  return "DarkPawns-" .. DarkPawns.version .. "." .. name
end

ui.palette = {
  paper = "#EFE7D6",
  paperDeep = "#E5DAC1",
  ink = "#1A1614",
  inkMuted = "#56504A",
  oxblood = "#A8201A",
  canvas = "#0a0908",
}

-- DESIGN.md typography, with its own fallbacks: players rarely have the
-- site's fonts installed, and Georgia or the system serif stands in. The
-- display face appears only in the lockup, which is a picture.
ui.fonts = {
  body = "'Source Serif 4', Georgia, serif",
  mono = "'JetBrains Mono', 'Fira Code', monospace",
}

ui.dockPercent = 32 -- share of the window width the dock takes

-- The lockup, as the site header draws it: the pawn, then DARK over PAWNS in
-- DM Serif Display. A package cannot install fonts and a label cannot draw
-- SVG, so scripts/render_mudlet_lockup.py renders the header's own drawing
-- and CSS to a picture, at the CSS size and at twice it. The dock shows it
-- unscaled; Qt takes the @2x file on high-density screens. Written to the
-- profile directory at load, because a label image has to be a file.
ui.lockupPNG = [[
{{LOCKUP_PNG_BASE64}}
]]
ui.lockup2xPNG = [[
{{LOCKUP_2X_PNG_BASE64}}
]]
ui.lockupHeight = 55 -- lockup.png's height: the header row is exactly the picture

local function decodeBase64(data)
  local alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"
  local lookup = {}
  for i = 1, #alphabet do
    lookup[alphabet:sub(i, i)] = i - 1
  end
  -- Decoded in runs of 1024 groups, so no single concat holds the image.
  local parts, out, bits, count = {}, {}, 0, 0
  for char in data:gmatch("[%w+/]") do
    bits = bits * 64 + lookup[char]
    count = count + 1
    if count == 4 then
      out[#out + 1] = string.char(math.floor(bits / 65536) % 256, math.floor(bits / 256) % 256, bits % 256)
      bits, count = 0, 0
      if #out == 1024 then
        parts[#parts + 1] = table.concat(out)
        out = {}
      end
    end
  end
  if count == 3 then
    out[#out + 1] = string.char(math.floor(bits / 1024) % 256, math.floor(bits / 4) % 256)
  elseif count == 2 then
    out[#out + 1] = string.char(math.floor(bits / 16) % 256)
  end
  parts[#parts + 1] = table.concat(out)
  return table.concat(parts)
end
ui.decodeBase64 = decodeBase64

local function writeImage(path, data)
  local file = io.open(path, "wb")
  if not file then
    return false
  end
  file:write(decodeBase64(data))
  file:close()
  return true
end

local function writeLockup()
  local path = getMudletHomeDir() .. "/darkpawns-lockup.png"
  if not writeImage(path, ui.lockupPNG) then
    return nil
  end
  writeImage(getMudletHomeDir() .. "/darkpawns-lockup@2x.png", ui.lockup2xPNG)
  return path
end

local function dockWidth()
  local width = getMainWindowSize()
  return math.floor(width * ui.dockPercent / 100)
end

local function transparent(label)
  label:setStyleSheet("background-color: transparent;")
end

local function escapeHTML(text)
  return tostring(text or ""):gsub("&", "&amp;"):gsub("<", "&lt;"):gsub(">", "&gt;")
end

-- Maps C's eight qualitative diag_char_to_char bands (0..7) to bar fill %.
local combatBandPercent = {
  [0] = 100, [1] = 95, [2] = 82, [3] = 62,
  [4] = 40,  [5] = 22, [6] = 8,  [7] = 5,
}

-- An eyebrow: the site's small uppercase section label in Oxblood.
local function eyebrow(name, text)
  local label = Geyser.Label:new({ name = name, height = 20, v_policy = Geyser.Fixed }, ui.box)
  transparent(label)
  label:echo(string.format(
    [[<span style="font-family: %s; font-size: 11px; font-weight: bold; color: %s;">%s</span>]],
    ui.fonts.mono, ui.palette.oxblood, text))
  return label
end

local function formatNumber(n)
  local s = tostring(math.floor(tonumber(n) or 0))
  local out = s:reverse():gsub("(%d%d%d)", "%1,"):reverse()
  return (out:gsub("^,", ""))
end

function ui.build()
  if ui.dock then
    ui.dock:show()
    ui.layout()
    ui.map:raise()
    return
  end

  -- The chassis: Paper-Deep, an Ink rule on the edge facing the game text.
  ui.dock = Geyser.Label:new({
    name = id("dock"),
    x = "-" .. ui.dockPercent .. "%", y = 0,
    width = ui.dockPercent .. "%", height = "100%",
  })
  ui.dock:setStyleSheet(string.format(
    "background-color: %s; border-left: 1px solid %s;", ui.palette.paperDeep, ui.palette.ink))

  ui.box = Geyser.VBox:new({
    name = id("box"), x = "4%", y = "1%", width = "92%", height = "98%",
  }, ui.dock)

  -- The lockup, drawn at its own size from the left edge: never stretched.
  ui.header = Geyser.Label:new({
    name = id("header"), height = ui.lockupHeight, v_policy = Geyser.Fixed,
  }, ui.box)
  local lockup = writeLockup()
  if lockup then
    ui.header:setStyleSheet(string.format(
      [[background-color: transparent; background-image: url("%s"); background-repeat: no-repeat; background-position: left center;]],
      lockup))
  else
    transparent(ui.header)
  end

  ui.status = Geyser.Label:new({ name = id("status"), height = 24, v_policy = Geyser.Fixed }, ui.box)
  ui.status:setStyleSheet(string.format(
    "background-color: transparent; border-top: 1px solid %s;", ui.palette.ink))
  ui.status:echo(string.format([[<span style="font-family: %s; color: %s;">Not in the game yet</span>]],
    ui.fonts.body, ui.palette.inkMuted))

  -- Progression + world time on one compact mono line.
  ui.meta = Geyser.Label:new({ name = id("meta"), height = 18, v_policy = Geyser.Fixed }, ui.box)
  transparent(ui.meta)

  -- Gauges: the reading in ink text, the bar as a thin rule of colour. HP is
  -- Oxblood, mana Ink, movement Ink-Muted: all three read by label first.
  ui.gauges, ui.readings = {}, {}
  for _, spec in ipairs({
    { key = "hp", label = "HP", colour = ui.palette.oxblood },
    { key = "mp", label = "MANA", colour = ui.palette.ink },
    { key = "mv", label = "MOVE", colour = ui.palette.inkMuted },
  }) do
    local reading = Geyser.Label:new({
      name = id("reading." .. spec.key), height = 19, v_policy = Geyser.Fixed,
    }, ui.box)
    transparent(reading)
    reading.label = spec.label
    ui.readings[spec.key] = reading

    local gauge = Geyser.Gauge:new({
      name = id("gauge." .. spec.key), height = 8, v_policy = Geyser.Fixed,
    }, ui.box)
    gauge.front:setStyleSheet(string.format("background-color: %s; border: none;", spec.colour))
    gauge.back:setStyleSheet(string.format(
      "background-color: %s; border: 1px solid %s;", ui.palette.paper, ui.palette.ink))
    gauge.text:setStyleSheet("background-color: transparent;")
    gauge:setValue(0, 1, "")
    ui.gauges[spec.key] = gauge
  end

  -- Combat target condition bar (qualitative bands only, matching diagnose).
  ui.targetReading = Geyser.Label:new({ name = id("targetReading"), height = 19, v_policy = Geyser.Fixed }, ui.box)
  transparent(ui.targetReading)
  ui.targetGauge = Geyser.Gauge:new({ name = id("targetGauge"), height = 6, v_policy = Geyser.Fixed }, ui.box)
  ui.targetGauge.front:setStyleSheet(string.format("background-color: %s; border: none;", ui.palette.oxblood))
  ui.targetGauge.back:setStyleSheet(string.format(
    "background-color: %s; border: 1px solid %s;", ui.palette.paper, ui.palette.ink))
  ui.targetGauge.text:setStyleSheet("background-color: transparent;")
  ui.targetGauge:setValue(0, 100, "")

  -- Active spells strip (visible affects from do_score).
  ui.affects = Geyser.Label:new({ name = id("affects"), height = 22, v_policy = Geyser.Fixed }, ui.box)
  transparent(ui.affects)

  -- Party snapshot above the map (Group.Info).
  eyebrow(id("partyLabel"), "PARTY")
  ui.party = Geyser.Label:new({ name = id("party"), height = 46, v_policy = Geyser.Fixed }, ui.box)
  transparent(ui.party)

  eyebrow(id("mapLabel"), "MAP")
  ui.map = Geyser.Mapper:new({ name = id("map"), v_stretch_factor = 3 }, ui.box)

  -- Tabbed lower panel: CHAT | ROOM | GEAR.
  ui.tabBar = Geyser.HBox:new({ name = id("tabBar"), height = 24, v_policy = Geyser.Fixed }, ui.box)
  ui.tabs = {}
  ui.activeTab = ui.activeTab or "chat"
  ui.chatUnread = false
  for _, spec in ipairs({
    { key = "chat", label = "CHAT" },
    { key = "room", label = "ROOM" },
    { key = "gear", label = "GEAR" },
  }) do
    local tab = Geyser.Label:new({ name = id("tab." .. spec.key) }, ui.tabBar)
    tab.key = spec.key
    tab.labelText = spec.label
    tab:setClickCallback(function() ui.selectTab(spec.key) end)
    ui.tabs[spec.key] = tab
  end

  ui.lowerPane = Geyser.Label:new({ name = id("lowerPane"), v_stretch_factor = 2 }, ui.box)
  transparent(ui.lowerPane)

  ui.chat = Geyser.MiniConsole:new({
    name = id("chat"),
    x = 0, y = 0, width = "100%", height = "100%",
    color = ui.palette.canvas,
    fontSize = 10,
    autoWrap = true,
    scrollBar = true,
  }, ui.lowerPane)

  ui.roomPane = Geyser.Label:new({
    name = id("roomPane"),
    x = 0, y = 0, width = "100%", height = "100%",
  }, ui.lowerPane)
  ui.roomPane:setStyleSheet(string.format(
    "background-color: %s; border: 1px solid %s; padding: 6px; qproperty-alignment: 'AlignTop | AlignLeft';",
    ui.palette.paper, ui.palette.ink))

  ui.gearPane = Geyser.Label:new({
    name = id("gearPane"),
    x = 0, y = 0, width = "100%", height = "100%",
  }, ui.lowerPane)
  ui.gearPane:setStyleSheet(string.format(
    "background-color: %s; border: 1px solid %s; padding: 6px; qproperty-alignment: 'AlignTop | AlignLeft';",
    ui.palette.paper, ui.palette.ink))

  ui.selectTab(ui.activeTab)

  -- The profile has one map widget, made when the first dock was built.
  -- Placing it doesn't raise it, and a dock built later (after an upgrade)
  -- is drawn over it, so bring it back to the top.
  ui.map:raise()
  ui.layout()
end

function ui.layout()
  setBorderRight(dockWidth())
end

function ui.hide()
  if ui.dock then
    ui.dock:hide()
  end
  setBorderRight(0)
end

local function setReading(reading, current, maximum)
  reading:echo(string.format(
    [[<table width="100%%" cellspacing="0" cellpadding="0"><tr>]] ..
    [[<td style="font-family: %s; font-size: 11px; font-weight: bold; color: %s;">%s</td>]] ..
    [[<td align="right" style="font-family: %s; font-size: 12px; color: %s;">%d / %d</td>]] ..
    [[</tr></table>]],
    ui.fonts.mono, ui.palette.inkMuted, reading.label, ui.fonts.mono, ui.palette.ink, current, maximum))
  reading.value = { current, maximum }
end

-- Char.Vitals: {"hp","maxhp","mp","maxmp","mv","maxmv"}
function ui.updateVitals()
  local vitals = gmcp.Char and gmcp.Char.Vitals
  if not (ui.gauges and vitals) then
    return
  end
  for key, gauge in pairs(ui.gauges) do
    local current, maximum = tonumber(vitals[key]), tonumber(vitals["max" .. key])
    if current and maximum then
      gauge:setValue(math.max(current, 0), math.max(maximum, 1), "")
      setReading(ui.readings[key], current, maximum)
    end
  end
end

-- Char.Status: {"name","level","race","class","gold"}
function ui.updateStatus()
  local status = gmcp.Char and gmcp.Char.Status
  if not (ui.status and status) then
    return
  end
  ui.status:echo(string.format(
    [[<span style="font-family: %s; color: %s;"><b style="color: %s;">%s</b> &middot; level %s %s %s &middot; %s gold</span>]],
    ui.fonts.body, ui.palette.inkMuted, ui.palette.ink,
    escapeHTML(status.name or ""), escapeHTML(status.level or "?"),
    escapeHTML(status.race or ""), escapeHTML(status.class or ""),
    formatNumber(status.gold or 0)))
end

-- Char.Progression + World.Time: compact mono meta row.
function ui.updateMeta()
  if not ui.meta then
    return
  end
  local prog = gmcp.Char and gmcp.Char.Progression
  local wt = gmcp.World and gmcp.World.Time
  local leftParts = {}
  if prog then
    if prog.position and prog.position ~= "" then
      leftParts[#leftParts + 1] = escapeHTML(prog.position)
    end
    if tonumber(prog.tnl) and tonumber(prog.tnl) > 0 then
      leftParts[#leftParts + 1] = formatNumber(prog.tnl) .. " tnl"
    end
    if tonumber(prog.bank_gold) and tonumber(prog.bank_gold) > 0 then
      leftParts[#leftParts + 1] = "bank " .. formatNumber(prog.bank_gold) .. "g"
    end
  end
  local rightText = ""
  if wt and wt.hour ~= nil then
    local clock = string.format("%02d:00", tonumber(wt.hour) or 0)
    local skyOrSun = (wt.sky and wt.sky ~= "" and wt.sky) or (wt.sunlight or "")
    if skyOrSun ~= "" then
      rightText = escapeHTML(clock .. " · " .. skyOrSun)
    else
      rightText = escapeHTML(clock)
    end
  end
  ui.meta:echo(string.format(
    [[<table width="100%%" cellspacing="0" cellpadding="0"><tr>]] ..
    [[<td style="font-family: %s; font-size: 11px; color: %s;">%s</td>]] ..
    [[<td align="right" style="font-family: %s; font-size: 11px; color: %s;">%s</td>]] ..
    [[</tr></table>]],
    ui.fonts.mono, ui.palette.inkMuted, table.concat(leftParts, " &middot; "),
    ui.fonts.mono, ui.palette.inkMuted, rightText))
end

-- Char.Combat: {"fighting","target","condition","health_bucket"}
function ui.updateCombat()
  if not (ui.targetReading and ui.targetGauge) then
    return
  end
  local combat = gmcp.Char and gmcp.Char.Combat
  if combat and combat.fighting then
    local bucket = tonumber(combat.health_bucket) or 0
    local pct = combatBandPercent[bucket] or 0
    ui.targetGauge:setValue(pct, 100, "")
    ui.targetReading:echo(string.format(
      [[<table width="100%%" cellspacing="0" cellpadding="0"><tr>]] ..
      [[<td style="font-family: %s; font-size: 11px; font-weight: bold; color: %s;">TARGET &middot; %s</td>]] ..
      [[<td align="right" style="font-family: %s; font-size: 11px; color: %s;">%s</td>]] ..
      [[</tr></table>]],
      ui.fonts.mono, ui.palette.oxblood, escapeHTML(combat.target or "unknown"),
      ui.fonts.mono, ui.palette.ink, escapeHTML(combat.condition or "")))
  else
    ui.targetGauge:setValue(0, 100, "")
    ui.targetReading:echo(string.format(
      [[<span style="font-family: %s; font-size: 11px; color: %s;">TARGET &middot; none</span>]],
      ui.fonts.mono, ui.palette.inkMuted))
  end
end

-- Char.Affects: {"affects":["armor","sanctuary"]}
function ui.updateAffects()
  if not ui.affects then
    return
  end
  local aff = gmcp.Char and gmcp.Char.Affects
  local list = aff and aff.affects
  if type(list) ~= "table" or #list == 0 then
    ui.affects:echo(string.format(
      [[<span style="font-family: %s; font-size: 11px; color: %s;">No active spells</span>]],
      ui.fonts.mono, ui.palette.inkMuted))
    return
  end
  local badges = {}
  for _, name in ipairs(list) do
    badges[#badges + 1] = string.format(
      [[<span style="font-family: %s; font-size: 11px; color: %s; background-color: %s; border: 1px solid %s;">&nbsp;%s&nbsp;</span>]],
      ui.fonts.mono, ui.palette.ink, ui.palette.paper, ui.palette.ink, escapeHTML(name))
  end
  ui.affects:echo(table.concat(badges, " "))
end

-- Group.Info: {"grouped","leader","members":[...]}
function ui.updateParty()
  if not ui.party then
    return
  end
  local grp = gmcp.Group and gmcp.Group.Info
  if not (grp and grp.grouped and type(grp.members) == "table" and #grp.members > 0) then
    ui.party:echo(string.format(
      [[<span style="font-family: %s; font-size: 11px; color: %s;">Solo (not in a group)</span>]],
      ui.fonts.mono, ui.palette.inkMuted))
    return
  end
  local rows = {}
  for i, m in ipairs(grp.members) do
    if i > 4 then
      rows[#rows + 1] = string.format(
        [[<tr><td colspan="2" style="font-family: %s; font-size: 11px; color: %s;">+%d more</td></tr>]],
        ui.fonts.mono, ui.palette.inkMuted, #grp.members - 4)
      break
    end
    local color = m.same_room and ui.palette.ink or ui.palette.inkMuted
    local prefix = m.leader and "* " or "  "
    local away = m.same_room and "" or " (away)"
    rows[#rows + 1] = string.format(
      [[<tr><td style="font-family: %s; font-size: 11px; color: %s;">%s%s L%s%s</td>]] ..
      [[<td align="right" style="font-family: %s; font-size: 11px; color: %s;">%d/%d hp &middot; %dm</td></tr>]],
      ui.fonts.mono, color, prefix, escapeHTML(m.name or ""), escapeHTML(m.level or "?"), away,
      ui.fonts.mono, color, tonumber(m.hp) or 0, tonumber(m.maxhp) or 0, tonumber(m.mp) or 0)
  end
  ui.party:echo([[<table width="100%" cellspacing="0" cellpadding="0">]] .. table.concat(rows) .. "</table>")
end

-- Room.Entities: {"num","players":[...],"mobs":[...],"items":[...]}
function ui.updateRoomEntities()
  if not ui.roomPane then
    return
  end
  local ent = gmcp.Room and gmcp.Room.Entities
  if not ent then
    ui.roomPane:echo(string.format(
      [[<span style="font-family: %s; font-size: 11px; color: %s;">No room data yet.</span>]],
      ui.fonts.mono, ui.palette.inkMuted))
    return
  end
  local sections = {}
  local function addSection(title, rows)
    if #rows == 0 then
      return
    end
    sections[#sections + 1] = string.format(
      [[<div style="font-family: %s; font-size: 11px; font-weight: bold; color: %s;">%s</div>%s]],
      ui.fonts.mono, ui.palette.oxblood, title, table.concat(rows))
  end

  local playerRows = {}
  for _, p in ipairs(ent.players or {}) do
    local fight = p.fighting and string.format([[ <span style="color: %s;">[fighting]</span>]], ui.palette.oxblood) or ""
    playerRows[#playerRows + 1] = string.format(
      [[<div style="font-family: %s; font-size: 11px; color: %s;">&bull; %s <span style="color: %s;">(%s)</span>%s</div>]],
      ui.fonts.mono, ui.palette.ink, escapeHTML(p.name), ui.palette.inkMuted, escapeHTML(p.position or ""), fight)
  end
  addSection("PLAYERS", playerRows)

  local mobRows = {}
  for _, m in ipairs(ent.mobs or {}) do
    local fight = m.fighting and string.format([[ <span style="color: %s;">[fighting]</span>]], ui.palette.oxblood) or ""
    mobRows[#mobRows + 1] = string.format(
      [[<div style="font-family: %s; font-size: 11px; color: %s;">&bull; %s%s <span style="color: %s;">(%s)</span></div>]],
      ui.fonts.mono, ui.palette.ink, escapeHTML(m.name), fight, ui.palette.inkMuted, escapeHTML(m.target or ""))
  end
  addSection("MOBS", mobRows)

  local itemRows = {}
  for _, it in ipairs(ent.items or {}) do
    itemRows[#itemRows + 1] = string.format(
      [[<div style="font-family: %s; font-size: 11px; color: %s;">&bull; %s <span style="color: %s;">(%s)</span></div>]],
      ui.fonts.mono, ui.palette.ink, escapeHTML(it.name), ui.palette.inkMuted, escapeHTML(it.target or ""))
  end
  addSection("ITEMS", itemRows)

  if #sections == 0 then
    ui.roomPane:echo(string.format(
      [[<span style="font-family: %s; font-size: 11px; color: %s;">Nothing else visible here.</span>]],
      ui.fonts.mono, ui.palette.inkMuted))
    return
  end
  ui.roomPane:echo(table.concat(sections, "<br>"))
end

-- Char.Items.Eq + Char.Items.Inv
function ui.updateGear()
  if not ui.gearPane then
    return
  end
  local items = gmcp.Char and gmcp.Char.Items
  local eq = items and items.Eq
  local inv = items and items.Inv
  local sections = {}

  if type(eq) == "table" then
    local slots = {}
    for slot in pairs(eq) do
      slots[#slots + 1] = slot
    end
    table.sort(slots)
    if #slots > 0 then
      local rows = {}
      for _, slot in ipairs(slots) do
        local entry = eq[slot]
        rows[#rows + 1] = string.format(
          [[<div style="font-family: %s; font-size: 11px; color: %s;"><span style="color: %s;">%s:</span> %s</div>]],
          ui.fonts.mono, ui.palette.ink, ui.palette.inkMuted, escapeHTML(slot), escapeHTML(entry and entry.name or ""))
      end
      sections[#sections + 1] = string.format(
        [[<div style="font-family: %s; font-size: 11px; font-weight: bold; color: %s;">EQUIPPED</div>%s]],
        ui.fonts.mono, ui.palette.oxblood, table.concat(rows))
    end
  end

  if type(inv) == "table" and #inv > 0 then
    local names = {}
    for _, entry in ipairs(inv) do
      names[#names + 1] = escapeHTML(entry.name or "")
    end
    sections[#sections + 1] = string.format(
      [[<div style="font-family: %s; font-size: 11px; font-weight: bold; color: %s;">INVENTORY (%d)</div>]] ..
      [[<div style="font-family: %s; font-size: 11px; color: %s;">%s</div>]],
      ui.fonts.mono, ui.palette.oxblood, #inv, ui.fonts.mono, ui.palette.ink, table.concat(names, " &middot; "))
  end

  if #sections == 0 then
    ui.gearPane:echo(string.format(
      [[<span style="font-family: %s; font-size: 11px; color: %s;">Carrying nothing.</span>]],
      ui.fonts.mono, ui.palette.inkMuted))
    return
  end
  ui.gearPane:echo(table.concat(sections, "<br>"))
end

function ui.renderTabBar()
  if not ui.tabs then
    return
  end
  for key, tab in pairs(ui.tabs) do
    local active = (key == ui.activeTab)
    if active then
      tab:setStyleSheet(string.format(
        "background-color: %s; border-top: 1px solid %s; border-left: 1px solid %s; border-right: 1px solid %s;",
        ui.palette.paper, ui.palette.ink, ui.palette.ink, ui.palette.ink))
    else
      tab:setStyleSheet("background-color: transparent; border: none;")
    end
    local dot = (key == "chat" and ui.chatUnread and not active) and " &bull;" or ""
    local colour = active and ui.palette.oxblood or ui.palette.inkMuted
    tab:echo(string.format(
      [[<center><span style="font-family: %s; font-size: 11px; font-weight: bold; color: %s;">%s%s</span></center>]],
      ui.fonts.mono, colour, tab.labelText, dot))
  end
end

function ui.selectTab(name)
  if name ~= "chat" and name ~= "room" and name ~= "gear" then
    return
  end
  ui.activeTab = name
  if name == "chat" then
    ui.chatUnread = false
  end
  if ui.chat then
    if name == "chat" then ui.chat:show() else ui.chat:hide() end
  end
  if ui.roomPane then
    if name == "room" then ui.roomPane:show() else ui.roomPane:hide() end
  end
  if ui.gearPane then
    if name == "gear" then ui.gearPane:show() else ui.gearPane:hide() end
  end
  ui.renderTabBar()
end

function ui.markChatUnread()
  if ui.activeTab ~= "chat" then
    ui.chatUnread = true
    ui.renderTabBar()
  end
end

DarkPawns.on("ui.vitals", "gmcp.Char.Vitals", ui.updateVitals)
DarkPawns.on("ui.status", "gmcp.Char.Status", ui.updateStatus)
DarkPawns.on("ui.progression", "gmcp.Char.Progression", ui.updateMeta)
DarkPawns.on("ui.worldtime", "gmcp.World.Time", ui.updateMeta)
DarkPawns.on("ui.combat", "gmcp.Char.Combat", ui.updateCombat)
DarkPawns.on("ui.affects", "gmcp.Char.Affects", ui.updateAffects)
DarkPawns.on("ui.party", "gmcp.Group.Info", ui.updateParty)
DarkPawns.on("ui.room", "gmcp.Room.Entities", ui.updateRoomEntities)
DarkPawns.on("ui.items.inv", "gmcp.Char.Items.Inv", ui.updateGear)
DarkPawns.on("ui.items.eq", "gmcp.Char.Items.Eq", ui.updateGear)
DarkPawns.on("ui.resize", "sysWindowResizeEvent", function() if ui.dock and not ui.dock.hidden then ui.layout() end end)

-- Mudlet's built-in starter interface draws its own gauges and chat for
-- games without one. Dark Pawns has one, so ask it to stand aside rather
-- than draw two of everything. (It does this by itself when the package
-- arrives through the server's Client.GUI offer; a hand import needs this.)
if BaseUI and type(BaseUI.standAside) == "function" and not (BaseUI.settings and BaseUI.settings.standingAside) then
  BaseUI.standAside(nil, DarkPawns.packageName)
end

ui.build()
ui.updateVitals()
ui.updateStatus()
ui.updateMeta()
ui.updateCombat()
ui.updateAffects()
ui.updateParty()
ui.updateRoomEntities()
ui.updateGear()
