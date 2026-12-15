-- 令牌桶限流器
-- KEYS[1]: 限流器唯一标识
-- ARGV[1]: 请求令牌数 (通常为1)
-- ARGV[2]: 令牌生成速率 (每秒)
-- ARGV[3]: 桶容量

local key = KEYS[1]
local requested = tonumber(ARGV[1])
local rate = tonumber(ARGV[2])
local capacity = tonumber(ARGV[3])
local window = tonumber(ARGV[4]) or 0

-- 获取当前时间（Redis服务器时间）
local now = redis.call('TIME')
local nowInSeconds = tonumber(now[1])

-- Model request limits promise a maximum per window, not only an average
-- token refill rate. Keep the old bucket as an additional migration guard.
local nowInMilliseconds = nowInSeconds * 1000 + math.floor(tonumber(now[2]) / 1000)
if window > 0 then
    if requested <= 0 then
        return redis.error_reply('requested tokens must be positive')
    end
    redis.call('ZREMRANGEBYSCORE', KEYS[2], '-inf', nowInMilliseconds - window * 1000)
    if redis.call('ZSCORE', KEYS[2], ARGV[5]) then
        return 1
    end
    local ttl = redis.call('PTTL', KEYS[2])
    if ttl < window * 1000 then
        redis.call('PEXPIRE', KEYS[2], window * 1000)
    end
    if redis.call('ZCARD', KEYS[2]) >= math.floor(capacity / requested) then
        return 0
    end
end

-- 获取桶状态
local bucket = redis.call('HMGET', key, 'tokens', 'last_time', 'capacity', 'requested', 'rate')
local tokens = tonumber(bucket[1])
local last_time = tonumber(bucket[2])
local previous_capacity = tonumber(bucket[3])
local previous_requested = tonumber(bucket[4])
local previous_rate = tonumber(bucket[5])

-- 初始化桶（首次请求或过期）
if not tokens or not last_time then
    tokens = capacity
    last_time = nowInSeconds
else
    -- 计算新增令牌
    local elapsed = math.max(0, nowInSeconds - last_time)
    if window > 0 and previous_capacity and previous_requested and previous_requested > 0 and previous_rate then
        -- Keep the same outstanding request debt when a live policy changes
        -- capacity or token units. Raising a limit must take effect immediately.
        local replenished = math.min(previous_capacity, tokens + elapsed * previous_rate)
        local used_requests = math.max(0, (previous_capacity - replenished) / previous_requested)
        tokens = math.max(0, capacity - used_requests * requested)
    else
        -- Buckets created before policy metadata was stored retain their
        -- existing migration guard on the first request after an upgrade.
        tokens = math.min(capacity, tokens + elapsed * rate)
    end
    last_time = nowInSeconds
end

-- 判断是否允许请求
local allowed = false
if tokens >= requested then
    tokens = tokens - requested
    allowed = true
end

---- 更新桶状态并设置过期时间
redis.call('HMSET', key, 'tokens', tokens, 'last_time', last_time,
    'capacity', capacity, 'requested', requested, 'rate', rate)
-- Idle users must not leave permanent bucket keys behind.
if rate > 0 then
    local expiration = math.ceil(capacity / rate) + 60
    if redis.call('TTL', key) < expiration then
        redis.call('EXPIRE', key, expiration)
    end
end

if allowed and window > 0 then
    redis.call('ZADD', KEYS[2], nowInMilliseconds, ARGV[5])
    local ttl = redis.call('PTTL', KEYS[2])
    if ttl < window * 1000 then
        redis.call('PEXPIRE', KEYS[2], window * 1000)
    end
end

return allowed and 1 or 0
