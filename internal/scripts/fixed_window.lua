-- KEYS[1] = hash key (example ratelimit:abc-123:fixed_window)
-- ARGV[1] = period in seconds
-- ARGV[2] = limit
-- Returns: {passes, hitcount, firsthit, remaining, period} : {int64, int64, int64, int64, int64}
redis.replicate_commands()
local key = KEYS[1]
local period_ms = tonumber(ARGV[1])*1000
local limit = tonumber(ARGV[2])

-- The TIME command returns the current server time as a two items lists: 
-- a Unix timestamp (seconds since epoch) and 
-- the amount of microseconds already elapsed in the current second. 
local now = redis.call('TIME')
local now_in_millis = math.floor(now[1] * 1000 + now[2] / 1000)

--- the debugger has some weird formatting, so I'm going to leave this here
-- redis.debug(string.format("%.0f", now_in_millis)) 

local hitcount = 0
local firsthit

if redis.call('EXISTS', key) == 1 then
    local data = redis.call('HMGET', key, 'hitcount', 'firsthit')
    hitcount = tonumber(data[1]) or 0
    firsthit = tonumber(data[2]) or now_in_millis    
    -- Check if window has expired
    if now_in_millis - firsthit >= period_ms then
        -- Reset window
        hitcount = 0
        firsthit = now_in_millis
    end
else -- key not found
    hitcount = 0
    firsthit = now_in_millis
end

hitcount = hitcount + 1

local passes = 1
local remaining = limit - hitcount
if hitcount > limit then
    passes = 0
    remaining = 0
end

redis.call('HMSET', key, 'hitcount', hitcount, 'firsthit', firsthit)

local nowSeconds = tonumber(now[1])
local remaining_ttl = firsthit + period_ms - now_in_millis
redis.log(redis.LOG_WARNING,"!!!MY WARNING!!!" .. "period=" .. tostring(ARGV[1]) .. " ttl=" .. tostring(remaining_ttl))

redis.debug(string.format("%.0f", math.max(math.ceil(remaining_ttl))))

-- a helper function which I'm going to leave here, returns these values to client
-- do return redis.error_reply("period=" .. tostring(ARGV[1]) .. " ttl=" .. tostring(remaining_ttl)) end
redis.call('PEXPIRE', key, math.max(math.ceil(remaining_ttl), 1))
    
return {passes, hitcount, firsthit, remaining, period_ms}
