package breaker

import (
	"context"
	"errors"
	"net"

	"github.com/redis/go-redis/v9"
)

// RedisHook puts a breaker in front of every command a go-redis client sends,
// including pipelines. Add it with client.AddHook.
type RedisHook struct {
	b *Breaker
}

func NewRedisHook(b *Breaker) RedisHook {
	return RedisHook{b: b}
}

func (h RedisHook) DialHook(next redis.DialHook) redis.DialHook {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		return next(ctx, network, addr)
	}
}

// handshakeCommands are sent by go-redis itself while setting up a new
// connection. They must bypass the breaker: when it is half-open, the trial
// command opens a fresh connection, and blocking its handshake would make the
// trial fail even though Redis is back.
var handshakeCommands = map[string]struct{}{
	"hello": {}, "auth": {}, "select": {}, "client": {}, "readonly": {},
}

func (h RedisHook) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		if _, ok := handshakeCommands[cmd.Name()]; ok {
			return next(ctx, cmd)
		}
		done, err := h.b.Allow()
		if err != nil {
			cmd.SetErr(err)
			return err
		}
		err = next(ctx, cmd)
		done(!isFailure(ctx, err))
		return err
	}
}

func (h RedisHook) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return func(ctx context.Context, cmds []redis.Cmder) error {
		// go-redis sends part of the handshake (CLIENT SETINFO and so on) as
		// a pipeline.
		if allHandshake(cmds) {
			return next(ctx, cmds)
		}
		done, err := h.b.Allow()
		if err != nil {
			for _, cmd := range cmds {
				cmd.SetErr(err)
			}
			return err
		}
		err = next(ctx, cmds)
		done(!isFailure(ctx, err))
		return err
	}
}

func allHandshake(cmds []redis.Cmder) bool {
	if len(cmds) == 0 {
		return false
	}
	for _, cmd := range cmds {
		if _, ok := handshakeCommands[cmd.Name()]; !ok {
			return false
		}
	}
	return true
}

// isFailure reports whether err means Redis itself is unhealthy. A reply
// error from the server (wrong type, NOGROUP and so on) or a missing key
// shows the server is up, and a caller that cancelled says nothing about Redis.
func isFailure(ctx context.Context, err error) bool {
	if err == nil || errors.Is(err, redis.Nil) {
		return false
	}
	var replyErr redis.Error
	if errors.As(err, &replyErr) {
		return false
	}
	if errors.Is(err, context.Canceled) && ctx.Err() != nil {
		return false
	}
	return true
}
