-- =================================================================================
-- PROJECT: UART SMS Forwarder
-- DEVICE:  Air780EHM
-- VERSION: 1.0.5
-- 协议说明：
--   上行（MCU -> 模块）：CMD_START:{json}:CMD_END
--   下行（模块 -> MCU）：SMS_START:{json}:SMS_END
-- =================================================================================

PROJECT = "uart_sms_forwarder"
VERSION = "1.0.6"

log.info("main", PROJECT, VERSION)

-- 1. 引入必要库
sys = require("sys")

-- 2. 全局配置与变量
-- [注意] 如果接单片机物理引脚，通常是 uart.UART_1；如果是USB调试，用 uart.VUART_0
local uartid = uart.VUART_0
local max_buffer_size = 50
local msg_buffer = {}
local uart_recv_buffer = ""
local call_ring_count = 0
local call_answered = false
local call_session_token = 0
local auto_answer_delay_ms = 3500
local voice_initialized = false

-- Call recording config. This follows the official Air780EHM cc_record_save demo:
-- enable cc.record once after phone init, start metadata on SPEECH_START, finish on DISCONNECTED.
local auto_answer_calls = true
local record_calls = true
local record_engine_enabled = false
local record_buffer_size = 48000
local record_upload_buff1 = nil
local record_upload_buff2 = nil
local record_download_buff1 = nil
local record_download_buff2 = nil
local record_b64_buff = nil
local active_record_id = nil
local active_record_from = nil
local active_record_seq = 0
local active_record_chunks = 0
local last_call_from = "unknown"

-- ========== 关键：禁用自动数据连接 ==========
mobile.setAuto(0)

-- 3. 看门狗
if wdt then
    wdt.init(9000)
    sys.timerLoopStart(wdt.feed, 3000)
end

uart.setup(uartid, 115200, 8, 1)
log.info("System", "UART 初始化成功")

-- =================================================================================
-- 工具函数区
-- =================================================================================

function get_mobile_info()
    local info = {}
    -- 使用 status 判断：0=未注册 1=已注册 2=搜索中 3=拒绝 5=漫游注册
    local net_stat = mobile.status()
    local iccid = mobile.iccid()
    info.sim_ready = (iccid ~= nil and iccid ~= "" and iccid ~= "unknown")
    info.iccid = iccid or "unknown"
    info.imsi = mobile.imsi() or "unknown"
    info.number = mobile.number(0) or ""  -- 获取手机号，可能为空

    -- 获取信号强度指标
    local csq = mobile.csq() or 0 -- 范围 0-31，越大越好
    info.csq = csq
    info.rssi = mobile.rssi() or -113  -- 范围 0到-114，值越大越好
    info.rsrp = mobile.rsrp() or -140  -- 范围 -44到-140，值越大越好 (4G模块)
    info.rsrq = mobile.rsrq() or -20   -- 范围 -3到-19.5，值越大越好 (4G模块)

    -- 根据 CSQ 判断信号等级（仅供参考，4G模块应参考rsrp/rsrq）
    if csq == 0 or csq == 99 then
        info.signal_level = 0
        info.signal_desc = "无信号"
    else
        info.signal_level = csq
        info.signal_desc = csq >= 20 and "强" or (csq >= 10 and "中" or "弱")
    end

    info.is_registered = (net_stat == 1 or net_stat == 5)
    info.is_roaming = net_stat == 5
    info.uptime = mcu.ticks2() -- 单位为秒

    -- https://docs.openluat.com/osapi/core/mobile/#mobileflymodeindex-enable
    -- 查询飞行模式状态
    -- mobile.flymode() 返回当前飞行模式状态：true 表示飞行模式启用，false 表示飞行模式禁用
    -- 实测永远返回 false？即使飞行模式已启用
    info.flymode = mobile.flymode()

    return info
end

function send_to_uart(data)
    local ok, json_str = pcall(json.encode, data)
    if ok and json_str then
        uart.write(uartid, "SMS_START:" .. json_str .. ":SMS_END\r\n")
        return true
    else
        log.error("UART", "JSON Encode Failed", json_str)
        return false
    end
end


local function bool_flag(value)
    return value == true or value == 1 or value == "1" or value == "true"
end

local function clear_record_buff(buff)
    if not buff then
        return
    end
    if buff.clear then
        buff:clear()
    elseif buff.del then
        buff:del()
    end
end

local function init_record_buffers()
    if record_upload_buff1 and record_upload_buff2 and record_download_buff1 and record_download_buff2 and record_b64_buff then
        return true
    end
    if not zbuff or not zbuff.create then
        return false, "zbuff unavailable"
    end

    local ok, err = pcall(function()
        -- Official demo uses 48000-byte buffers. The size is a multiple of 640.
        record_upload_buff1 = zbuff.create(record_buffer_size, 0)
        record_upload_buff2 = zbuff.create(record_buffer_size, 0)
        record_download_buff1 = zbuff.create(record_buffer_size, 0)
        record_download_buff2 = zbuff.create(record_buffer_size, 0)
        record_b64_buff = zbuff.create(math.ceil(record_buffer_size * 1.35) + 64, 0)
    end)
    if not ok then
        record_upload_buff1 = nil
        record_upload_buff2 = nil
        record_download_buff1 = nil
        record_download_buff2 = nil
        record_b64_buff = nil
        return false, tostring(err)
    end
    return true
end

local function call_quality_info()
    if not cc or not cc.quality then
        return 8000, "unknown"
    end
    local ok, quality = pcall(cc.quality)
    if not ok then
        return 8000, "unknown"
    end
    if quality == 2 then
        return 16000, "high"
    elseif quality == 1 then
        return 8000, "low"
    end
    return 8000, "unknown"
end

local function send_call_record_chunk(is_downlink, point)
    local source = nil
    -- Current Air780EHM firmware reports buffer 1 or 2 in its cc.on("record") callback.
    if is_downlink then
        source = (point == 1) and record_download_buff1 or record_download_buff2
    else
        source = (point == 1) and record_upload_buff1 or record_upload_buff2
    end

    if not source then
        return false
    end

    local used = source:used()
    if not used or used <= 0 then
        return false
    end

    if active_record_id and record_b64_buff then
        record_b64_buff:clear()
        local b64_len = source:toBase64(record_b64_buff)
        if b64_len and b64_len > 0 then
            active_record_seq = active_record_seq + 1
            active_record_chunks = active_record_chunks + 1
            send_to_uart({
                type = "call_record_chunk",
                record_id = active_record_id,
                direction = is_downlink and "downlink" or "uplink",
                seq = active_record_seq,
                data = record_b64_buff:toStr(0, b64_len)
            })
        else
            send_to_uart({
                type = "call_record_error",
                record_id = active_record_id,
                timestamp = os.time(),
                error = "base64 encode failed"
            })
        end
    end

    clear_record_buff(source)
    return true
end

local function flush_call_record_buffers()
    send_call_record_chunk(false, 1)
    send_call_record_chunk(false, 2)
    send_call_record_chunk(true, 1)
    send_call_record_chunk(true, 2)
end

local function enable_call_record_engine()
    if record_engine_enabled then
        return true
    end
    if not voice_initialized then
        send_to_uart({type = "call_record_error", timestamp = os.time(), error = "voice call system is not initialized"})
        return false
    end
    if not cc or not cc.record or not cc.on then
        send_to_uart({type = "call_record_error", timestamp = os.time(), error = "cc.record or cc.on unavailable"})
        return false
    end

    local ok, err = init_record_buffers()
    if not ok then
        send_to_uart({type = "call_record_error", timestamp = os.time(), error = "record buffer init failed: " .. tostring(err)})
        return false
    end

    -- Keep the same order as the official demo: cc.record(true, ...), then cc.on("record", callback).
    local rec_ok, rec_ret = pcall(cc.record, true, record_upload_buff1, record_upload_buff2, record_download_buff1, record_download_buff2)
    if not rec_ok or rec_ret == false then
        send_to_uart({
            type = "call_record_error",
            timestamp = os.time(),
            error = rec_ok and "cc.record start failed" or tostring(rec_ret)
        })
        return false
    end

    local cb_ok, cb_err = pcall(cc.on, "record", function(is_downlink, point)
        local ok2, err2 = pcall(send_call_record_chunk, is_downlink, point)
        if not ok2 then
            log.error("Call", "record callback failed", tostring(err2))
        end
    end)
    if not cb_ok then
        send_to_uart({type = "call_record_error", timestamp = os.time(), error = "cc.on record failed: " .. tostring(cb_err)})
        return false
    end

    record_engine_enabled = true
    log.info("Call", "call record engine enabled")
    return true
end

local function disable_call_record_engine()
    record_engine_enabled = false
    if cc and cc.record then
        pcall(cc.record, false)
    end
end

local function start_call_recording_session(phone_num)
    if not record_calls then
        return false
    end
    if active_record_id then
        return true
    end
    if not record_engine_enabled and not enable_call_record_engine() then
        return false
    end

    active_record_id = tostring(os.time()) .. "_" .. tostring(mcu.ticks2())
    active_record_from = phone_num or last_call_from or "unknown"
    active_record_seq = 0
    active_record_chunks = 0

    local sample_rate, quality = call_quality_info()
    send_to_uart({
        type = "call_record_started",
        record_id = active_record_id,
        timestamp = os.time(),
        from = active_record_from,
        sample_rate = sample_rate,
        format = "pcm_s16le",
        quality = quality
    })
    return true
end

local function stop_call_recording_session(status, err_msg)
    if not active_record_id then
        return
    end

    flush_call_record_buffers()

    if active_record_chunks == 0 and not err_msg then
        status = "no_audio"
        err_msg = "no audio chunks received from cc.record callback"
    end

    send_to_uart({
        type = "call_record_finished",
        record_id = active_record_id,
        timestamp = os.time(),
        status = status or "finished",
        error = err_msg
    })

    active_record_id = nil
    active_record_from = nil
    active_record_seq = 0
    active_record_chunks = 0
end

function process_uart_command(cmd_data)
    if not cmd_data.action then
        send_to_uart({type = "error", msg = "missing action"})
        return
    end

    if cmd_data.action == "send_sms" and cmd_data.to and cmd_data.content then
        local request_id = cmd_data.request_id or os.time()
        local to = cmd_data.to
        local content = cmd_data.content
        -- 在协程中同步发送短信
        sys.taskInit(function()
            log.info("CMD", "发送短信 ->", to)
            local result = sms.sendLong(to, content).wait()
            send_to_uart({
                type = "sms_send_result",
                success = result == true,
                request_id = request_id,
                to = to,
                timestamp = os.time()
            })
        end)

    elseif cmd_data.action == "get_status" then
        send_to_uart({
            type = "status_response",
            timestamp = os.time(),
            mem_kb = math.floor(collectgarbage("count")),
            cellular_enabled = cellular_enabled,
            version = VERSION,
            mobile = get_mobile_info()
        })

    elseif cmd_data.action == "set_flymode" and cmd_data.enabled ~= nil then
        -- 规范化为布尔值：兼容 true/false、1/0、"true"/"false"
        -- Lua 中 0 也是真值，必须显式转换
        local flymode_enabled = (cmd_data.enabled == true or cmd_data.enabled == 1 or
                                 cmd_data.enabled == "true" or cmd_data.enabled == "1")

        -- 设置飞行模式（0 表示 sim0）
        -- enabled = true 表示启用飞行模式（禁用蜂窝网络）
        -- enabled = false 表示禁用飞行模式（启用蜂窝网络）
        mobile.flymode(0, flymode_enabled)

        if not flymode_enabled then
            mobile.setAuto(0) -- 退出飞行模式后，确保不自动拨号
        end

        send_to_uart({
            type = "cmd_response",
            action = "set_flymode",
            result = "ok"
        })

    elseif cmd_data.action == "reset_stack" then
        log.info("CMD", "重启协议栈")
        mobile.reset()
        mobile.setAuto(0)
        send_to_uart({type = "cmd_response", action = "reset_stack", result = "ok"})


    elseif cmd_data.action == "set_call_recording" then
        if cmd_data.auto_answer ~= nil then
            auto_answer_calls = bool_flag(cmd_data.auto_answer)
        end
        if cmd_data.record ~= nil then
            record_calls = bool_flag(cmd_data.record)
            if record_calls then
                enable_call_record_engine()
            else
                stop_call_recording_session("stopped")
                disable_call_record_engine()
            end
        end
        send_to_uart({
            type = "cmd_response",
            action = "set_call_recording",
            result = "ok",
            auto_answer = auto_answer_calls,
            record = record_calls,
            record_engine = record_engine_enabled
        })

    elseif cmd_data.action == "reboot_mcu" then
        log.info("CMD", "重启模块")
        pm.reboot()
        send_to_uart({type = "cmd_response", action = "reboot_mcu", result = "ok"})
    else
        send_to_uart({type = "error", msg = "unknown command"})
    end
end

-- =================================================================================
-- 事件监听区
-- =================================================================================

sys.subscribe("SMS_INC", function(phone, content)
    log.info("Event", "收到短信:", phone)
    local msg = {
        type = "incoming_sms",
        timestamp = os.time(),
        from = phone,
        content = content
    }
    table.insert(msg_buffer, msg)
    if #msg_buffer > max_buffer_size then
        table.remove(msg_buffer, 1) -- 移除旧的
    end
    sys.publish("NEW_MSG_IN_BUFFER")
end)

sys.subscribe("SIM_IND", function(status)
    send_to_uart({type = "sim_event", status = status})
end)

-- Call event handling. Based on the official Air780EHM cc_record_save demo state flow.
sys.subscribe("CC_IND", function(state)
    log.info("Call", "CC_IND", state)

    if state == "READY" then
        log.info("Call", "voice call ready")
        sys.publish("CC_READY")

    elseif state == "INCOMINGCALL" then
        if call_ring_count == 0 then
            local phone_num = "unknown"
            if cc and cc.lastNum then
                local ok, value = pcall(cc.lastNum)
                if ok and value and value ~= "" then
                    phone_num = value
                end
            end
            last_call_from = phone_num
            log.info("Call", "incoming number", phone_num)

            send_to_uart({
                type = "incoming_call",
                timestamp = os.time(),
                from = phone_num
            })
        end

        call_ring_count = call_ring_count + 1

        local function answer_incoming_call(reason)
            if call_answered or not auto_answer_calls or not voice_initialized or not cc or not cc.accept then
                return
            end
            call_answered = true
            local accept_ok, accept_ret = pcall(cc.accept, 0)
            send_to_uart({
                type = "cmd_response",
                action = "auto_answer_call",
                result = (accept_ok and accept_ret ~= false) and "ok" or "failed",
                reason = reason,
                error = accept_ok and nil or tostring(accept_ret)
            })
            if not accept_ok or accept_ret == false then
                call_answered = false
            end
        end

        if auto_answer_calls and call_ring_count >= 2 then
            answer_incoming_call("second_ring")
        elseif auto_answer_calls and call_ring_count == 1 then
            call_session_token = call_session_token + 1
            local token = call_session_token
            sys.timerStart(function()
                if token == call_session_token then
                    answer_incoming_call("single_ring_timeout")
                end
            end, auto_answer_delay_ms)
        end

    elseif state == "SPEECH_START" then
        log.info("Call", "speech start", last_call_from)
        start_call_recording_session(last_call_from)

    elseif state == "DISCONNECTED" then
        log.info("Call", "call disconnected")
        call_ring_count = 0
        call_answered = false
        call_session_token = call_session_token + 1
        stop_call_recording_session("finished")
        send_to_uart({
            type = "call_disconnected",
            timestamp = os.time(),
            from = last_call_from
        })

    elseif state == "HANGUP_CALL_DONE" or state == "MAKE_CALL_FAILED" then
        call_ring_count = 0
        call_answered = false
        call_session_token = call_session_token + 1
        stop_call_recording_session("failed", state)
    end
end)

sys.taskInit(function()
    local cc_ready = sys.waitUntil("CC_READY", 30000)
    if not cc_ready then
        send_to_uart({type = "call_record_error", timestamp = os.time(), error = "voice call system did not become ready"})
        return
    end
    if not cc or not cc.init then
        send_to_uart({type = "call_record_error", timestamp = os.time(), error = "cc.init unavailable"})
        return
    end

    -- This installation has no external ES8311 codec.  The previously validated
    -- UART recording flow uses the LuatOS default multimedia device (0).
    local cc_ok, cc_ret = pcall(cc.init, 0)
    log.info("Call", "cc.init", cc_ok, cc_ret, 0)
    if not cc_ok or cc_ret == false then
        send_to_uart({type = "call_record_error", timestamp = os.time(), error = "voice call initialization failed"})
        return
    end

    voice_initialized = true
    if record_calls then
        enable_call_record_engine()
    end
end)

uart.on(uartid, "receive", function(id, len)
    local chunk = uart.read(id, len)
    if not chunk then return end

    uart_recv_buffer = uart_recv_buffer .. chunk

    -- 使用与下行一致的包围标志：CMD_START:{json}:CMD_END
    while true do
        local start_pos = uart_recv_buffer:find("CMD_START:", 1, true)
        if not start_pos then break end

        local end_pos = uart_recv_buffer:find(":CMD_END", start_pos + 10, true)
        if not end_pos then break end  -- 数据未接收完整，等待下次

        -- 提取 JSON 部分
        local json_str = uart_recv_buffer:sub(start_pos + 10, end_pos - 1)
        -- 移除已处理的数据
        uart_recv_buffer = uart_recv_buffer:sub(end_pos + 8)

        if #json_str > 0 then
            local success, cmd = pcall(json.decode, json_str)
            if success and cmd then
                process_uart_command(cmd)
            else
                log.warn("UART", "JSON解析失败:", json_str:sub(1, 50))
                send_to_uart({type="error", msg="Invalid JSON"})
            end
        end
    end

    -- 溢出保护：如果缓冲区过大且找不到有效包，清空
    if #uart_recv_buffer > 4096 then
        log.error("UART", "Buffer Overflow - 清空缓冲区")
        uart_recv_buffer = ""
        send_to_uart({type="error", msg="Buffer overflow, cleared"})
    end
end)

sys.taskInit(function()
    while true do
        if #msg_buffer == 0 then
            sys.waitUntil("NEW_MSG_IN_BUFFER")
        end
        while #msg_buffer > 0 do
            local msg = table.remove(msg_buffer, 1)
            if msg then
                send_to_uart(msg)
                sys.wait(50)
            end
        end
        if collectgarbage("count") > 1024 then
            collectgarbage("collect")
        end
    end
end)

sys.taskInit(function()
    sys.wait(5000)
    send_to_uart({
        type = "system_ready",
        project = PROJECT,
        version = VERSION,
        data_disabled = true
    })
    while true do
        sys.wait(60000)
        local info = get_mobile_info()
        send_to_uart({
            type = "heartbeat",
            rssi = info.rssi,
            signal_level = info.signal_level,
            signal_desc = info.signal_desc,
            net_reg = info.is_registered,
            flymode = info.flymode,
            sim_ready = info.sim_ready,
            mem = math.floor(collectgarbage("count"))
        })
    end
end)

sys.run()
