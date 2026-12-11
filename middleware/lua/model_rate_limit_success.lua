-- Successful requests and in-flight reservations share one sliding window.
-- KEYS[1] is the legacy success list; KEYS[2] is the new reservation sorted set.
-- ARGV: action, request ID, window milliseconds, maximum, legacy cutoff, success.
local action = ARGV[1]
local member = ARGV[2]
local window = tonumber(ARGV[3])
local clock = redis.call('TIME')
local now = tonumber(clock[1]) * 1000 + math.floor(tonumber(clock[2]) / 1000)

local function retain_window(key)
    local ttl = redis.call('PTTL', key)
    if ttl < window then
        redis.call('PEXPIRE', key, window)
    end
end

if action == 'reserve' then
    redis.call('ZREMRANGEBYSCORE', KEYS[2], '-inf', now - window)
    -- A lost Redis response can cause the client to replay this script after
    -- the reservation was already applied. Do not reject our own slot.
    if redis.call('ZSCORE', KEYS[2], member) then
        retain_window(KEYS[2])
        return 1
    end
    -- Preserve successes recorded before an upgrade until their window expires.
    while true do
        local oldest = redis.call('LINDEX', KEYS[1], -1)
        if not oldest or oldest > ARGV[5] then
            break
        end
        redis.call('RPOP', KEYS[1])
    end
    -- A live configuration update may lengthen the window even when this
    -- request is rejected. Neither counter may expire at the old shorter TTL.
    retain_window(KEYS[1])
    retain_window(KEYS[2])
    local count = redis.call('LLEN', KEYS[1]) + redis.call('ZCARD', KEYS[2])
    if count >= tonumber(ARGV[4]) then
        return 0
    end
    redis.call('ZADD', KEYS[2], now, member)
    retain_window(KEYS[2])
    return 1
elseif action == 'renew' then
    -- Never resurrect a completed or released reservation.
    if not redis.call('ZSCORE', KEYS[2], member) then
        return 0
    end
    redis.call('ZADD', KEYS[2], now, member)
    retain_window(KEYS[2])
    return 1
elseif action == 'complete' then
    if ARGV[6] == '1' then
        redis.call('ZADD', KEYS[2], now, member)
        retain_window(KEYS[2])
    else
        redis.call('ZREM', KEYS[2], member)
    end
    return 1
end
return redis.error_reply('unknown model rate limit action')
