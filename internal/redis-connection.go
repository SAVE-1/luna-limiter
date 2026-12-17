package internal

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unsafe"

	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"
)

type RedisEntry struct {
	HitCount int64 `redis:"hitcount"`
	FirstHit int64 `redis:"firsthit"`
	ok       bool
}

func (i RedisEntry) Found() bool {
	return i.ok
}

func (i *RedisEntry) Reset() {
	i.HitCount = 1
	i.FirstHit = time.Now().Unix()
}

type RedisResponse struct {
	Passes     bool
	HitCount   int64
	FirstHit   int64
	Remaining  int64
	ResetsUnix int64
}

func (i RedisResponse) String() string {
	var b strings.Builder
	b.Grow(128) // preallocate enough
	b.WriteString("[ passes: ")
	b.WriteString(strconv.FormatBool(i.Passes))
	b.WriteString(", hit-count: ")
	b.WriteString(strconv.FormatInt(i.HitCount, 10))
	b.WriteString(", first-hit: ")
	b.WriteString(strconv.FormatInt(i.FirstHit, 10))
	b.WriteString(", remaining: ")
	b.WriteString(strconv.FormatInt(i.Remaining, 10))
	b.WriteString(", resets-unix: ")
	b.WriteString(strconv.FormatInt(i.ResetsUnix, 10))
	b.WriteString(" ]")

	return b.String()
}

type RedisLuaScripts struct {
	FixedWindow *redis.Script
}

func (t *RedisLuaScripts) ratelimitAlgorithmFactory(algo string) *redis.Script {
	switch algo {
	case "fixed_window":
		return t.FixedWindow
	default:
		// add error, rather than this
		return t.FixedWindow
	}
}

type RedisConnection struct {
	Address     string
	Username    string
	Password    string
	Logger      *zap.Logger
	RedisClient *redis.Client
	/* TBH, I'm not entirely sure if this is the right way to about this, 
		but at least now they (Lua-scripts) should be pre-generated.  */
	LuaScripts  RedisLuaScripts
}

func NewRedisConnection(address, username, password string, logger *zap.Logger) *RedisConnection {
	var scriptRepo RedisLuaScripts = RedisLuaScripts{FixedWindow: redis.NewScript(ScriptFixedWindow)}

	return &RedisConnection{
		Address:     address,
		Username:    username,
		Password:    password,
		Logger:      logger,
		RedisClient: nil,
		LuaScripts:  scriptRepo,
	}
}

func (i RedisEntry) String() string {
	var b strings.Builder
	b.Grow(128) // preallocate enough

	b.WriteString("[ hit-count: ")
	b.WriteString(strconv.FormatInt(i.HitCount, 10))
	b.WriteString(", first-hit: ")
	b.WriteString(strconv.FormatInt(i.FirstHit, 10))
	b.WriteString(" ]")

	return b.String()
}

func (h *RedisConnection) ProcessRatelimitRequest(hashName string, period int, limit int, algo string) (RedisResponse, error) {
	if h.RedisClient == nil {
		h.Logger.Error("ERROR: RedisClient is nil!")
		return RedisResponse{}, errors.New("redis client not initialized")
	}
	ctx := context.Background()

	values := []interface{}{period, limit}

	var e RedisResponse

	algorithm := h.LuaScripts.ratelimitAlgorithmFactory(algo)

	res, err := algorithm.Run(ctx, h.RedisClient, []string{hashName}, values...).Result()

	if err != nil {
		h.Logger.Error("error with redis", zap.Error(err))
		return RedisResponse{}, err
	}

	cast_values, ok := res.([]interface{})

    if !ok || len(cast_values) != 5 {
        return RedisResponse{}, fmt.Errorf("unexpected script result: %#v", res)
    }

	passes := does_pass(cast_values[0].(int64))
	hitCount := cast_values[1].(int64)
	firstHit := cast_values[2].(int64)
	remaining := cast_values[3].(int64)

	e.Passes = passes
	e.HitCount = hitCount
	e.FirstHit = firstHit
	e.Remaining = remaining

	return e, nil
}

// I was thinking of leaf functions, this should be one, so I'm pretty sure it is going to get inlined, so no perf penalty here
func does_pass(t int64) bool {
	return t == 1
}

// https://redis.uptrace.dev/guide/lua-scripting.html#redis-script
// https://github.com/go-redis/redis_rate/blob/v9/rate.go
// https://github.com/go-redis/redis_rate/blob/v9/lua.go

const entryCost = int64(unsafe.Sizeof(RedisEntry{}))
func (h *RedisConnection) GetRedisEntryCostFunction() func(RedisEntry) int64 {
	return func(RedisEntry) int64 { return entryCost }
}

func (h *RedisConnection) HIncrBy(ctx context.Context, key string, field string, count int64) error {
	err := h.RedisClient.HIncrBy(ctx, key, field, count).Err()

	if err != nil {
		h.Logger.Error("error with incrementing")
		return err
	}

	return nil
}

// OpenRedisConnection initializes the Redis client, and attempts tp validate client connection by issuing a PING.
// Returns a ready-to-use client, or an error if the server is unreachable,
// the address is misconfigured, or authentication fails.
// The caller is responsible for closing the client when done.
func OpenRedisConnection(r *RedisConnection) (*redis.Client, error) {
	// these will be moved into environment vars in the future
	redisClient := redis.NewClient(&redis.Options{
		Addr:     r.Address,
		Username: r.Username, // use your Redis user. More info https://redis.io/docs/latest/operate/oss_and_stack/management/security/acl/
		Password: r.Password, // use your Redis password
	})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	_, err := redisClient.Ping(ctx).Result() // *net.OpError

	if err != nil {
		return nil, err
	}

	r.Logger.Info("Redis connection initialized successfully ")

	return redisClient, nil
}

func (h *RedisConnection) CloseRedisConnection() error {
	return h.RedisClient.Close()
}
