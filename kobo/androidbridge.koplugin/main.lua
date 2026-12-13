local Blitbuffer = require("ffi/blitbuffer")
local Device = require("device")
local Event = require("ui/event")
local Geom = require("ui/geometry")
local GestureRange = require("ui/gesturerange")
local InfoMessage = require("ui/widget/infomessage")
local InputContainer = require("ui/widget/container/inputcontainer")
local NetworkMgr = require("ui/network/manager")
local RenderImage = require("ui/renderimage")
local UIManager = require("ui/uimanager")
local WidgetContainer = require("ui/widget/container/widgetcontainer")
local logger = require("logger")
local JSON = require("json")
local sha2 = require("ffi/sha2")
local socket = require("socket")
local ssl = require("ssl")
local Screen = Device.screen
local _ = require("gettext")

local plugin_dir = debug.getinfo(1, "S").source:match("^@(.*)/[^/]*$")
local ok_cfg, config = pcall(dofile, plugin_dir .. "/config.lua")
if not ok_cfg then
    logger.warn("androidbridge: no usable config.lua:", config)
    return { disabled = true }
end

-- Set by the NickelMenu entry: open the app right away and go back to Nickel on exit.
local launched_from_nickel = os.getenv("KAB_AUTOSTART") == "1"
local autostarted = false

-- A full refresh every few big changes clears e-ink ghosting.
local FULL_REFRESH_EVERY = 6
-- Seconds after an input to look again for changes the app makes late, like a page still loading.
local FOLLOW_UPS = { 0.6, 1.5, 3 }
-- Seconds to wait for Wi-Fi and the first screen, on opening and after waking up, before giving up.
local CONNECT_TIMEOUT = 45

-- One HTTP/1.1 connection kept open between taps; opening a TLS connection costs the Kobo about 0.3 s.
local Conn = {}

local scheme, host, port = config.url:match("^(https?)://([^/:]+):?(%d*)")
local tls = scheme == "https"
port = tonumber(port) or (tls and 443 or 80)
-- nginx in front of the bridge keeps idle connections for 300 s; reconnecting earlier avoids sending on a closed one.
local MAX_IDLE = 240

-- Checks the certificate's DNS names against the host, wildcards included.
local function certMatches(conn)
    local san = conn:getpeercertificate():extensions()["2.5.29.17"]
    for _, name in ipairs(san and san.dNSName or {}) do
        if name == host then return true end
        local suffix = name:match("^%*(%..+)$")
        if suffix and host:sub(-#suffix) == suffix and not host:sub(1, -#suffix - 1):find("%.") then return true end
    end
    return false
end

function Conn:open()
    local sock = socket.tcp()
    sock:settimeout(5)
    local ok, err = sock:connect(host, port)
    if not ok then return nil, err end
    sock:setoption("tcp-nodelay", true)
    if tls then
        -- KOReader's own HTTPS skips certificate checks; this connection does them.
        local wrapped
        wrapped, err = ssl.wrap(sock, {
            mode = "client", protocol = "any", options = { "all", "no_sslv2", "no_sslv3", "no_tlsv1" },
            verify = "peer", cafile = "data/ca-bundle.crt",
        })
        if not wrapped then sock:close() return nil, err end
        sock = wrapped
        sock:sni(host)
        sock:settimeout(10)
        ok, err = sock:dohandshake()
        if not ok then sock:close() return nil, err end
        if not certMatches(sock) then sock:close() return nil, "certificate does not match " .. host end
    end
    self.sock = sock
    return true
end

function Conn:close()
    if self.sock then self.sock:close() end
    self.sock = nil
end

function Conn:roundtrip(path)
    local sock = self.sock
    local ok, err = sock:send("GET " .. path .. " HTTP/1.1\r\nHost: " .. host .. "\r\nAuthorization: Bearer " .. config.token .. "\r\n\r\n")
    if not ok then return nil, err end
    local line
    line, err = sock:receive("*l")
    if not line then return nil, err end
    local code = tonumber(line:match("^HTTP/%d%.%d (%d+)"))
    if not code then return nil, "bad status line" end
    local headers = {}
    while true do
        line, err = sock:receive("*l")
        if not line then return nil, err end
        if line == "" then break end
        local k, v = line:match("^([^:]+):%s*(.*)$")
        if k then headers[k:lower()] = v end
    end
    local body = ""
    if headers["transfer-encoding"] == "chunked" then
        local parts = {}
        while true do
            line, err = sock:receive("*l")
            if not line then return nil, err end
            local size = tonumber(line:match("^%x+"), 16)
            if not size or size == 0 then sock:receive("*l") break end
            parts[#parts + 1], err = sock:receive(size)
            if not parts[#parts] then return nil, err end
            sock:receive("*l")
        end
        body = table.concat(parts)
    elseif tonumber(headers["content-length"]) and tonumber(headers["content-length"]) > 0 then
        body, err = sock:receive(tonumber(headers["content-length"]))
        if not body then return nil, err end
    end
    if (headers["connection"] or ""):lower() == "close" then self:close() end
    return code, headers, body
end

-- A request that fails after it was sent is retried only for frame reads, which change nothing on the server.
-- Sends a GET. Opening the connection is retried for inputs, which is safe because the request has not left
-- the Kobo yet; frame reads are retried by their callers.
local function request(path)
    local connect_tries = path:find("^/api/input") and 3 or 1
    if Conn.sock and socket.gettime() - (Conn.last or 0) > MAX_IDLE then Conn:close() end
    for attempt = 1, 2 do
        local fresh = not Conn.sock
        if fresh then
            local ok, err
            for try = 1, connect_tries do
                ok, err = Conn:open()
                if ok then break end
                logger.warn("androidbridge: connect failed:", err)
                if try < connect_tries then socket.sleep(1) end
            end
            if not ok then return nil, {}, "" end
        end
        local code, headers, body = Conn:roundtrip(path)
        if code then
            Conn.last = socket.gettime()
            return code, headers, body
        end
        logger.warn("androidbridge: request failed:", headers)
        Conn:close()
        if fresh or attempt == 2 or not path:find("^/api/frame") then break end
    end
    return nil, {}, ""
end

-- updatePlugin replaces main.lua and _meta.lua with the bridge's copies when their SHA-256 differs; the new code
-- runs from the next start. Each file is checked against the bridge's hash before it replaces the old one.
local plugin_checked = false
local function updatePlugin()
    if plugin_checked then return end
    plugin_checked = true
    local code, _, body = request("/api/plugin")
    if code ~= 200 then return end
    local ok, manifest = pcall(JSON.decode, body)
    if not ok or type(manifest) ~= "table" or type(manifest.files) ~= "table" then return end
    for _, name in ipairs({ "main.lua", "_meta.lua" }) do
        local want = manifest.files[name]
        local path = plugin_dir .. "/" .. name
        local f = io.open(path, "rb")
        local current = f and f:read("*a")
        if f then f:close() end
        if type(want) == "string" and current and sha2.sha256(current) ~= want then
            local fcode, _, content = request("/api/plugin/" .. name)
            if fcode == 200 and sha2.sha256(content) == want then
                local tmp = path .. ".new"
                local out = io.open(tmp, "wb")
                if out and out:write(content) and out:close() then
                    if not os.rename(tmp, path) then
                        os.remove(path)
                        os.rename(tmp, path)
                    end
                    logger.info("androidbridge: updated", name, "to", want)
                end
            else
                logger.warn("androidbridge: update of", name, "failed:", fcode)
            end
        end
    end
end

local function numbers(s)
    local t = {}
    for v in (s or ""):gmatch("%d+") do t[#t + 1] = tonumber(v) end
    return t
end

local Remote = InputContainer:extend{
    name = "androidbridge_remote",
    covers_fullscreen = true,
}

function Remote:init()
    self.dimen = Geom:new{ x = 0, y = 0, w = Screen:getWidth(), h = Screen:getHeight() }
    self.canvas = Blitbuffer.new(self.dimen.w, self.dimen.h, Blitbuffer.TYPE_BB8)
    self.canvas:fill(Blitbuffer.COLOR_WHITE)
    self.scale, self.ox, self.oy = 1, 0, 0
    self.big_changes = 0
    local range = self.dimen
    self.ges_events = {
        Tap = { GestureRange:new{ ges = "tap", range = range } },
        Hold = { GestureRange:new{ ges = "hold", range = range } },
        Swipe = { GestureRange:new{ ges = "swipe", range = range } },
    }
    if Device:hasKeys() then
        self.key_events = {
            PageNext = { { Device.input.group.PgFwd } },
            PagePrev = { { Device.input.group.PgBack } },
        }
    end
end

function Remote:paintTo(bb, x, y)
    bb:blitFrom(self.canvas, x, y, 0, 0, self.dimen.w, self.dimen.h)
    if self.marker then
        local m = self.marker
        bb:paintBorder(x + m.x, y + m.y, m.w, m.h, 4, Blitbuffer.COLOR_BLACK, m.w / 2)
    end
end

-- Draws a PNG from the bridge into the canvas; returns the screen rectangle it covered.
function Remote:draw(data, headers)
    local screen = numbers(headers["x-screen"])
    local region = numbers(headers["x-region"])
    if #screen < 2 or #region < 4 then return nil end
    local sw, sh = self.dimen.w, self.dimen.h
    self.scale = math.min(sw / screen[1], sh / screen[2])
    self.ox = math.floor((sw - screen[1] * self.scale) / 2)
    self.oy = math.floor((sh - screen[2] * self.scale) / 2)
    local t = socket.gettime()
    local img = RenderImage:renderImageData(data, #data)
    self.decode_ms = (socket.gettime() - t) * 1000
    if not img then return nil end
    local rx, ry = self.ox + math.floor(region[1] * self.scale), self.oy + math.floor(region[2] * self.scale)
    local rw, rh = math.ceil(region[3] * self.scale), math.ceil(region[4] * self.scale)
    if self.scale ~= 1 then
        img = RenderImage:scaleBlitBuffer(img, rw, rh, true)
    end
    self.canvas:blitFrom(img, rx, ry, 0, 0, rw, rh)
    img:free()
    return Geom:new{ x = rx, y = ry, w = rw, h = rh }
end

function Remote:refresh(rect)
    if self.marker then
        rect = rect and rect:combine(self.marker) or self.marker
        self.marker = nil
    end
    if not rect then return end
    local kind = "ui"
    if rect.w * rect.h > 0.5 * self.dimen.w * self.dimen.h then
        self.big_changes = self.big_changes + 1
        kind = self.big_changes % FULL_REFRESH_EVERY == 0 and "full" or "partial"
    end
    UIManager:setDirty(self, function() return kind, rect end)
end

-- Fetches a path and applies the answer; returns "ok", "exit" or nil on failure. `since` is when the user touched the screen.
function Remote:fetch(path, since)
    local t0 = socket.gettime()
    local code, headers, data = request(path)
    local t1 = socket.gettime()
    local result, rect = "ok", nil
    if headers["x-exit"] == "1" then
        result = "exit"
    elseif code == 200 then
        rect = self:draw(data, headers)
        if not rect then result = nil end
    elseif code ~= 204 then
        logger.warn("androidbridge:", path, code)
        result = nil
    end
    if result == "ok" then
        self:refresh(rect)
        UIManager:forceRePaint()
    end
    local t2 = socket.gettime()
    if config.debug and (rect or since) then
        logger.info(string.format("androidbridge timing %s: total=%d request=%d server=%s bytes=%d decode=%d paint=%d region=%s",
            path:match("action=(%a+)") or (path:find("diff=1") and "followup" or "frame"),
            ((t2 - (since or t0)) * 1000), (t1 - t0) * 1000, headers["x-server-ms"] or "?", #data,
            rect and self.decode_ms or 0, (t2 - t1) * 1000 - (rect and self.decode_ms or 0),
            rect and (rect.w .. "x" .. rect.h) or "none"))
    end
    return result
end

function Remote:followUp()
    self:cancelFollowUps()
    self.follow_ups = {}
    for _, delay in ipairs(FOLLOW_UPS) do
        local check = function()
            if self.busy then return end
            local res = self:fetch("/api/frame?client=kobo&diff=1")
            if res == "exit" then self:leave() end
        end
        table.insert(self.follow_ups, check)
        UIManager:scheduleIn(delay, check)
    end
end

function Remote:cancelFollowUps()
    for _, check in ipairs(self.follow_ups or {}) do
        UIManager:unschedule(check)
    end
    self.follow_ups = nil
end

function Remote:send(path, pos)
    if self.failed then
        self:leave()
        return true
    end
    if self.busy then return true end
    local since = socket.gettime()
    self.busy = true
    self:cancelFollowUps()
    if pos then
        -- Instant touch feedback while Android works.
        self.marker = Geom:new{ x = pos.x - 18, y = pos.y - 18, w = 36, h = 36 }
        UIManager:setDirty(self, function() return "fast", self.marker end)
    end
    UIManager:nextTick(function()
        local res = self:fetch(path, since)
        self.busy = false
        if res == "exit" then
            self:leave()
        elseif not res then
            self:fail()
        else
            self:followUp()
        end
    end)
    return true
end

function Remote:toRemote(pos)
    return math.floor((pos.x - self.ox) / self.scale), math.floor((pos.y - self.oy) / self.scale)
end

function Remote:onTap(_, ges)
    local x, y = self:toRemote(ges.pos)
    return self:send(string.format("/api/input?client=kobo&action=tap&x=%d&y=%d", x, y), ges.pos)
end

function Remote:onHold(_, ges)
    local x, y = self:toRemote(ges.pos)
    return self:send(string.format("/api/input?client=kobo&action=hold&x=%d&y=%d", x, y), ges.pos)
end

local swipe_vec = {
    east = { 1, 0 }, west = { -1, 0 }, north = { 0, -1 }, south = { 0, 1 },
    northeast = { 1, -1 }, northwest = { -1, -1 }, southeast = { 1, 1 }, southwest = { -1, 1 },
}

function Remote:swipe(x1, y1, dx, dy)
    return self:send(string.format("/api/input?client=kobo&action=swipe&x1=%d&y1=%d&x2=%d&y2=%d",
        x1, y1, x1 + dx, y1 + dy))
end

function Remote:onSwipe(_, ges)
    -- Swiping down from the top edge opens the Kobo's light settings instead of Android's notification shade.
    if ges.direction == "south" and ges.pos.y < self.dimen.h * 0.06 and Device:hasFrontlight() then
        Device:showLightDialog()
        return true
    end
    local v = swipe_vec[ges.direction] or { 0, 0 }
    local x1, y1 = self:toRemote(ges.pos)
    local d = ges.distance / self.scale
    return self:swipe(x1, y1, v[1] * d, v[2] * d)
end

function Remote:onPageNext()
    return self:send("/api/input?client=kobo&action=page&dir=next")
end

function Remote:onPagePrev()
    return self:send("/api/input?client=kobo&action=page&dir=prev")
end

-- connect waits for Wi-Fi and the bridge, then draws the whole screen; touches are ignored meanwhile.
-- Wi-Fi can report success before the Kobo has an address, so it keeps trying until CONNECT_TIMEOUT.
-- message shows a note over the screen and remembers it, so leaving can close it: KOReader quits only once no
-- window is left open.
function Remote:message(text)
    local msg = InfoMessage:new{ text = text }
    self.messages = self.messages or {}
    table.insert(self.messages, msg)
    UIManager:show(msg)
    return msg
end

function Remote:connect(text)
    self.busy = true
    local msg = self:message(text)
    local started, done = socket.gettime(), false
    local function finish(res)
        if done then return end
        done = true
        self.busy = false
        UIManager:close(msg)
        if res == "ok" then
            UIManager:setDirty(self, "full")
            self:followUp()
            UIManager:scheduleIn(10, function()
                if not self.busy and not self.left then updatePlugin() end
            end)
        elseif res == "exit" then
            self:leave()
        else
            self:fail()
        end
    end
    UIManager:scheduleIn(CONNECT_TIMEOUT, function() finish(nil) end)
    local function try()
        if done or self.failed or self.left then return end
        local res = self:fetch("/api/frame?client=kobo")
        if not res and socket.gettime() - started < CONNECT_TIMEOUT - 3 then
            UIManager:scheduleIn(2, try)
            return
        end
        finish(res)
    end
    NetworkMgr:runWhenOnline(try)
end

function Remote:onResume()
    -- Wi-Fi went off with the Kobo asleep; the page on screen stays until a fresh one arrives.
    UIManager:scheduleIn(1, function() self:connect(_("Reconnecting…")) end)
end

function Remote:fail()
    if self.failed then return end
    self.failed = true
    self:cancelFollowUps()
    if not launched_from_nickel then
        UIManager:close(self)
        UIManager:show(InfoMessage:new{ text = _("The app is not reachable right now. Please try again later.") })
        return
    end
    -- Opened from the Kobo menu: the blank screen stays under the message, and KOReader exits on a timer,
    -- or at once on any touch, so the Kobo never stays stuck on it.
    self:message(_("The app is not reachable right now. Please try again later."))
    UIManager:scheduleIn(4, function() self:leave() end)
end

function Remote:leave()
    if self.left then return end
    self.left = true
    for _, msg in ipairs(self.messages or {}) do UIManager:close(msg) end
    UIManager:close(self)
    if launched_from_nickel then
        UIManager:broadcastEvent(Event:new("Exit"))
        -- Exit goes through KOReader's file browser; if anything keeps a window open, quit outright.
        UIManager:scheduleIn(3, function() UIManager:quit() end)
    end
end

function Remote:onSuspend()
    Conn:close()
end

function Remote:onCloseWidget()
    self:cancelFollowUps()
    Conn:close()
    self.canvas:free()
    UIManager:setDirty(nil, "full")
end

local AndroidBridge = WidgetContainer:extend{
    name = "androidbridge",
    is_doc_only = false,
}

function AndroidBridge:init()
    self.ui.menu:registerToMainMenu(self)
    if launched_from_nickel and not autostarted then
        autostarted = true
        -- Turn Wi-Fi on without asking, unless the user chose otherwise in KOReader.
        if G_reader_settings:hasNot("wifi_enable_action") then
            G_reader_settings:saveSetting("wifi_enable_action", "turn_on")
        end
        UIManager:nextTick(function() self:open() end)
    end
end

function AndroidBridge:addToMainMenu(menu_items)
    menu_items.androidbridge = {
        text = config.label or _("Android app"),
        sorting_hint = "main",
        callback = function() self:open() end,
    }
end

function AndroidBridge:open()
    -- The blank screen goes up before Wi-Fi is on, so KOReader's own screens never show in between.
    local remote = Remote:new{}
    UIManager:show(remote)
    remote:connect(_("Opening…"))
end

return AndroidBridge
