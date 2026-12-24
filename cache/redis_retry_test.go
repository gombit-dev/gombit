package cache

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

// lossyRedis is a server that runs a command and then drops the connection
// instead of answering, once per command name. It answers a repeated one.
type lossyRedis struct {
	mu   sync.Mutex
	runs map[string]int
}

func (s *lossyRedis) count(name string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.runs[name]
}

func (s *lossyRedis) serve(conn net.Conn) {
	defer func() { _ = conn.Close() }()
	r := bufio.NewReader(conn)
	for {
		args, err := readCommand(r)
		if err != nil {
			return
		}
		name := strings.ToLower(args[0])
		reply := "-ERR unknown command\r\n" // HELLO, CLIENT: go-redis goes on without them
		switch name {
		case "evalsha":
			reply = "-NOSCRIPT No matching script\r\n"
		case "incrby", "eval", "get", "set", "del":
			s.mu.Lock()
			s.runs[name]++
			first := s.runs[name] == 1
			s.mu.Unlock()
			if first {
				return
			}
			reply = map[string]string{"get": "$1\r\n7\r\n", "set": "+OK\r\n"}[name]
			if reply == "" {
				reply = ":2\r\n"
			}
		}
		if _, err := io.WriteString(conn, reply); err != nil {
			return
		}
	}
}

// readCommand reads one command, an array of bulk strings.
func readCommand(r *bufio.Reader) ([]string, error) {
	length := func(prefix byte) (int, error) {
		line, err := r.ReadString('\n')
		if err != nil {
			return 0, err
		}
		if line[0] != prefix {
			return 0, fmt.Errorf("line %q, want %q first", line, prefix)
		}
		return strconv.Atoi(strings.TrimSpace(line[1:]))
	}
	n, err := length('*')
	if err != nil {
		return nil, err
	}
	args := make([]string, n)
	for i := range args {
		size, err := length('$')
		if err != nil {
			return nil, err
		}
		arg := make([]byte, size+len("\r\n"))
		if _, err := io.ReadFull(r, arg); err != nil {
			return nil, err
		}
		args[i] = string(arg[:size])
	}
	return args, nil
}

// TestRedisCounterIsSentOnce is issue #700: a counter call whose reply is lost
// has been applied, so it fails and is not sent again. A call that can be
// repeated is.
func TestRedisCounterIsSentOnce(t *testing.T) {
	calls := []struct {
		name, command string
		call          func(context.Context, *Redis) error
		runs          int
	}{
		{"Increment", "incrby", func(ctx context.Context, c *Redis) error {
			_, err := c.Increment(ctx, "k", 1)
			return err
		}, 1},
		{"IncrementTTL", "eval", func(ctx context.Context, c *Redis) error {
			_, err := c.IncrementTTL(ctx, "k", 1, time.Minute)
			return err
		}, 1},
		{"DecrementExisting", "eval", func(ctx context.Context, c *Redis) error {
			_, _, err := c.DecrementExisting(ctx, "k", 1)
			return err
		}, 1},
		{"Get", "get", func(ctx context.Context, c *Redis) error {
			_, err := c.Get(ctx, "k", new(int))
			return err
		}, 2},
		{"Set", "set", func(ctx context.Context, c *Redis) error { return c.Set(ctx, "k", 1, 0) }, 2},
		{"Delete", "del", func(ctx context.Context, c *Redis) error { return c.Delete(ctx, "k") }, 2},
	}
	for _, tc := range calls {
		t.Run(tc.name, func(t *testing.T) {
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = ln.Close() })
			server := &lossyRedis{runs: map[string]int{}}
			go func() {
				for {
					conn, err := ln.Accept()
					if err != nil {
						return
					}
					go server.serve(conn)
				}
			}()
			client := redis.NewClient(&redis.Options{Addr: ln.Addr().String()})
			t.Cleanup(func() { _ = client.Close() })
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()

			err = tc.call(ctx, NewRedis(client))
			if got := server.count(tc.command); got != tc.runs {
				t.Errorf("the server ran %s %d times, want %d", tc.command, got, tc.runs)
			}
			if tc.runs == 1 && !errors.Is(err, io.EOF) {
				t.Errorf("error = %v, want the lost connection's", err)
			}
			if tc.runs > 1 && err != nil {
				t.Errorf("error = %v, want none after the retry", err)
			}
		})
	}
}
