-- Audio device setup for Air780EHM. Kept as an application module so that
-- main.lua can use the same initialization sequence as the official call demo.
local exaudio = require "exaudio"

local delay = 600
local version = rtos.version()
if version then
    local year = tonumber(version:match("V(%d+)"))
    if year and year >= 2026 then
        delay = 6
    end
end

local audio_configs = {
    model = "es8311",
    i2c_id = 1,
    pa_ctrl = 22,
    dac_ctrl = 20,
    dac_delay = delay,
    pa_delay = 100,
    dac_time_delay = 100,
    bits_per_sample = 16,
    pa_on_level = 1
}

local function initAudioDevice()
    if not exaudio.setup(audio_configs) then
        log.error("audio_drv", "exaudio setup failed")
        return false
    end
    exaudio.vol(70)
    exaudio.mic_vol(65)
    return true
end

return {
    initAudioDevice = initAudioDevice,
    getMultimediaId = function()
        return 0
    end
}
