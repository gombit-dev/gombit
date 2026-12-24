package cache

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

// Redis stores cache values in Redis.
type Redis struct {
	client *redis.Client
}

// NewRedis wraps a go-redis client with Gombit's cache contract.
func NewRedis(client *redis.Client) *Redis {
	return &Redis{client: client}
}

// Client returns the underlying go-redis client.
func (r *Redis) Client() *redis.Client {
	if r == nil {
		return nil
	}
	return r.client
}

// Get implements Cache.
func (r *Redis) Get(ctx context.Context, key string, dst any) (bool, error) {
	payload, err := r.client.Get(ctx, key).Bytes()
	if errors.Is(err, redis.Nil) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("cache: redis get %q: %w", key, err)
	}
	return true, decode(payload, dst)
}

// Set implements Cache.
func (r *Redis) Set(ctx context.Context, key string, value any, ttl time.Duration) error {
	if err := validateTTL(ttl); err != nil {
		return err
	}
	payload, err := encode(value)
	if err != nil {
		return err
	}
	if err := r.client.Set(ctx, key, payload, ttl).Err(); err != nil {
		return fmt.Errorf("cache: redis set %q: %w", key, err)
	}
	return nil
}

// Delete implements Cache.
func (r *Redis) Delete(ctx context.Context, keys ...string) error {
	if len(keys) == 0 {
		return nil
	}
	if err := r.client.Del(ctx, keys...).Err(); err != nil {
		return fmt.Errorf("cache: redis delete: %w", err)
	}
	return nil
}

// A counter call must not be applied twice. go-redis sends a command again when
// the connection is lost before its reply, and Redis may have run the first one
// (issue #700). The types below mark the counters' commands so that it does not:
// the call fails instead. Get, Set and Delete can be repeated, and still are.

// intOnce is an integer command go-redis sends once.
type intOnce struct{ *redis.IntCmd }

// NoRetry implements redis.Cmder.
func (intOnce) NoRetry() bool { return true }

// cmdOnce is a script call go-redis sends once.
type cmdOnce struct{ *redis.Cmd }

// NoRetry implements redis.Cmder.
func (cmdOnce) NoRetry() bool { return true }

// scriptOnce is a client whose EVALSHA and EVAL are sent once, for
// redis.Script.Run. Run still follows a NOSCRIPT reply with EVAL: the script did
// not run.
type scriptOnce struct{ *redis.Client }

// EvalSha implements redis.Scripter.
func (c scriptOnce) EvalSha(ctx context.Context, sha string, keys []string, args ...any) *redis.Cmd {
	return c.run(ctx, "evalsha", sha, keys, args)
}

// Eval implements redis.Scripter.
func (c scriptOnce) Eval(ctx context.Context, script string, keys []string, args ...any) *redis.Cmd {
	return c.run(ctx, "eval", script, keys, args)
}

func (c scriptOnce) run(ctx context.Context, name, script string, keys []string, args []any) *redis.Cmd {
	line := make([]any, 0, 3+len(keys)+len(args))
	line = append(line, name, script, len(keys))
	for _, key := range keys {
		line = append(line, key)
	}
	cmd := redis.NewCmd(ctx, append(line, args...)...)
	_ = c.Process(ctx, cmdOnce{cmd}) // the error is cmd's
	return cmd
}

// Increment implements Cache.
func (r *Redis) Increment(ctx context.Context, key string, delta int64) (int64, error) {
	cmd := redis.NewIntCmd(ctx, "incrby", key, delta)
	_ = r.client.Process(ctx, intOnce{cmd}) // the error is cmd's
	value, err := cmd.Result()
	if err != nil {
		return 0, fmt.Errorf("cache: redis increment %q: %w", key, err)
	}
	return value, nil
}

// incrementTTLScript increments KEYS[1] by ARGV[1] and, when the key has no
// expiry (PTTL -1: just created, or written without one), gives it ARGV[2]
// milliseconds: one atomic step on the server.
//
// Both scripts return the counter as GET has it, a string. Lua turns the
// integer INCRBY and DECRBY reply into a double, which rounds a counter above
// 2^53 and makes MaxInt64 come back as MinInt64 (issue #699).
var incrementTTLScript = redis.NewScript(`
redis.call('INCRBY', KEYS[1], ARGV[1])
local value = redis.call('GET', KEYS[1])
if redis.call('PTTL', KEYS[1]) == -1 then
	redis.call('PEXPIRE', KEYS[1], ARGV[2])
end
return value
`)

// decrementExistingScript takes ARGV[1] off KEYS[1] only if it exists: one
// atomic step, so a key that expired or was deleted is never recreated
// (DECRBY alone would make it, at a negative count, with no expiry).
var decrementExistingScript = redis.NewScript(`
if redis.call('EXISTS', KEYS[1]) == 0 then
	return {0, 0}
end
redis.call('DECRBY', KEYS[1], ARGV[1])
return {redis.call('GET', KEYS[1]), 1}
`)

// DecrementExisting implements Counter.
func (r *Redis) DecrementExisting(ctx context.Context, key string, delta int64) (int64, bool, error) {
	result, err := decrementExistingScript.Run(ctx, scriptOnce{r.client}, []string{key}, delta).Int64Slice()
	if err != nil {
		return 0, false, fmt.Errorf("cache: redis decrement %q: %w", key, err)
	}
	return result[0], result[1] == 1, nil
}

// IncrementTTL implements Counter.
func (r *Redis) IncrementTTL(ctx context.Context, key string, delta int64, ttl time.Duration) (int64, error) {
	if err := validateCounterTTL(ttl); err != nil {
		return 0, err
	}
	// PEXPIRE takes whole milliseconds; less than one would expire at once.
	ms := max(ttl.Milliseconds(), 1)
	value, err := incrementTTLScript.Run(ctx, scriptOnce{r.client}, []string{key}, delta, ms).Int64()
	if err != nil {
		return 0, fmt.Errorf("cache: redis increment %q: %w", key, err)
	}
	return value, nil
}
