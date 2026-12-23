package redis

import (
	"context"
	"errors"
	"net"
	"os"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	goredis "github.com/redis/go-redis/v9"
)

func splitRedisAddr(t *testing.T, addr string) (string, int) {
	t.Helper()
	host, portText, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatalf("split addr %q: %v", addr, err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatalf("parse port %q: %v", portText, err)
	}
	return host, port
}

func TestManager(t *testing.T) {
	t.Run("standalone open default and client lookup", func(t *testing.T) {
		mr := miniredis.RunT(t)
		host, port := splitRedisAddr(t, mr.Addr())
		env := redisTestEnv(t, map[string]string{
			"REDIS_HOST": host,
			"REDIS_PORT": strconv.Itoa(port),
		})
		cfg := ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("env.Err = %v", err)
		}

		mgr, err := Open(t.Context(), cfg, nil)
		if err != nil {
			t.Fatalf("Open = %v", err)
		}
		if got := mr.CurrentConnectionCount(); got != 0 {
			t.Fatalf("Open established %d connection(s), want 0", got)
		}
		if mgr.DefaultName() != "default" {
			t.Fatalf("DefaultName = %q", mgr.DefaultName())
		}
		if got := mgr.Names(); !reflect.DeepEqual(got, []string{"default"}) {
			t.Fatalf("Names = %v", got)
		}
		if mgr.Default() == nil {
			t.Fatal("Default = nil")
		}
		byEmpty, err := mgr.Client("")
		if err != nil || byEmpty != mgr.Default() {
			t.Fatalf("Client(\"\") = %v, %v", byEmpty, err)
		}
		byName, err := mgr.Client("default")
		if err != nil || byName != mgr.Default() {
			t.Fatalf("Client(default) = %v, %v", byName, err)
		}
		if err := byName.Ping(t.Context()); err != nil {
			t.Fatalf("Ping = %v", err)
		}
		if _, err := mgr.Client("missing"); err == nil || !strings.Contains(err.Error(), "missing") {
			t.Fatalf("Client(missing) error = %v", err)
		}
		if err := mgr.Close(); err != nil {
			t.Fatalf("Close = %v", err)
		}
		if err := mgr.Close(); err != nil {
			t.Fatalf("second Close = %v", err)
		}
	})

	t.Run("multi connections sorted names and db options", func(t *testing.T) {
		mr := miniredis.RunT(t)
		host, port := splitRedisAddr(t, mr.Addr())
		env := redisTestEnv(t, map[string]string{
			"REDIS_CONNECTIONS": "write,read",
			"REDIS_HOST":        host,
			"REDIS_PORT":        strconv.Itoa(port),
			"REDIS_WRITE_DB":    "1",
			"REDIS_READ_DB":     "2",
		})
		cfg := ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("env.Err = %v", err)
		}

		mgr, err := Open(t.Context(), cfg, nil)
		if err != nil {
			t.Fatalf("Open = %v", err)
		}
		defer mgr.Close()
		if mgr.DefaultName() != "write" {
			t.Fatalf("DefaultName = %q, want write", mgr.DefaultName())
		}
		if got := mgr.Names(); !reflect.DeepEqual(got, []string{"read", "write"}) {
			t.Fatalf("Names = %v", got)
		}
		readClient, err := mgr.Client("read")
		if err != nil {
			t.Fatalf("Client(read) = %v", err)
		}
		writeClient := mgr.Default()
		if readClient == writeClient {
			t.Fatal("read and write must be distinct clients")
		}
		readRaw, ok := readClient.Raw().(*goredis.Client)
		if !ok {
			t.Fatalf("read Raw type = %T", readClient.Raw())
		}
		writeRaw, ok := writeClient.Raw().(*goredis.Client)
		if !ok {
			t.Fatalf("write Raw type = %T", writeClient.Raw())
		}
		if readRaw.Options().DB != 2 || writeRaw.Options().DB != 1 {
			t.Fatalf("DBs = %d/%d, want 2/1", readRaw.Options().DB, writeRaw.Options().DB)
		}
	})

	t.Run("close joins multiple errors and stays idempotent", func(t *testing.T) {
		mr := miniredis.RunT(t)
		errA := errors.New("close a failed")
		errB := errors.New("close b failed")
		rawA := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
		rawB := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
		defer rawA.Close()
		defer rawB.Close()

		mgr := &Manager{
			clients: map[string]*Client{
				"a": {raw: &failingRaw{UniversalClient: rawA, err: errA}},
				"b": {raw: &failingRaw{UniversalClient: rawB, err: errB}},
			},
			names:       []string{"a", "b"},
			defaultName: "a",
		}
		err := mgr.Close()
		assertErrorContains(t, err, "close connection \"a\"", "close connection \"b\"")
		if !errors.Is(err, errA) || !errors.Is(err, errB) {
			t.Fatalf("Close error %v does not wrap both causes", err)
		}
		if err := mgr.Close(); err != nil {
			t.Fatalf("second Close = %v", err)
		}
	})
}

func TestOpenDoesNotConnect(t *testing.T) {
	mr := miniredis.RunT(t)
	host, port := splitRedisAddr(t, mr.Addr())

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	closedAddr := ln.Addr().String()
	_ = ln.Close()
	badHost, badPort := splitRedisAddr(t, closedAddr)

	const secret = "hunter2-secret-password"
	cfg := Config{
		Default: "a_good",
		Connections: map[string]ConnectionConfig{
			"a_good": {
				Mode:          "standalone",
				Host:          host,
				Port:          port,
				PoolSize:      10,
				DialTimeout:   time.Second,
				ReadTimeout:   time.Second,
				WriteTimeout:  time.Second,
				SlowThreshold: 50 * time.Millisecond,
			},
			"z_bad": {
				Mode:          "standalone",
				Host:          badHost,
				Port:          badPort,
				Password:      secret,
				PoolSize:      10,
				DialTimeout:   200 * time.Millisecond,
				ReadTimeout:   200 * time.Millisecond,
				WriteTimeout:  200 * time.Millisecond,
				SlowThreshold: 50 * time.Millisecond,
			},
		},
	}

	mgr, err := Open(t.Context(), cfg, nil)
	if err != nil {
		t.Fatalf("Open = %v, want lazy manager", err)
	}
	defer func() {
		if err := mgr.Close(); err != nil {
			t.Fatalf("Close = %v", err)
		}
	}()
	if got := mr.CurrentConnectionCount(); got != 0 {
		t.Fatalf("Open established %d connection(s), want 0", got)
	}

	if err := mgr.Default().Ping(t.Context()); err != nil {
		t.Fatalf("good connection Ping = %v", err)
	}
	bad, err := mgr.Client("z_bad")
	if err != nil {
		t.Fatalf("Client(z_bad) = %v", err)
	}
	if err := bad.Ping(t.Context()); err == nil {
		t.Fatal("bad connection Ping succeeded")
	} else {
		assertNoSecret(t, err.Error(), secret)
	}
	if _, err := bad.Get(t.Context(), "k"); err == nil {
		t.Fatal("bad connection Get succeeded")
	}
}

type failingRaw struct {
	goredis.UniversalClient
	err error
}

func (f *failingRaw) Close() error {
	_ = f.UniversalClient.Close()
	return f.err
}

func TestModes(t *testing.T) {
	t.Run("standalone options", func(t *testing.T) {
		cfg := ConnectionConfig{
			Mode:          "standalone",
			Host:          "10.0.0.1",
			Port:          6380,
			Username:      "user",
			Password:      "pass",
			DB:            4,
			PoolSize:      12,
			DialTimeout:   time.Second,
			ReadTimeout:   2 * time.Second,
			WriteTimeout:  3 * time.Second,
			SlowThreshold: 40 * time.Millisecond,
		}
		opt := standaloneOptions(cfg)
		if opt.Addr != "10.0.0.1:6380" || opt.Username != "user" || opt.Password != "pass" ||
			opt.DB != 4 || opt.PoolSize != 12 || opt.DialTimeout != time.Second ||
			opt.ReadTimeout != 2*time.Second || opt.WriteTimeout != 3*time.Second {
			t.Fatalf("standalone options = %+v", opt)
		}
		raw, err := newRawClient(cfg)
		if err != nil {
			t.Fatalf("newRawClient = %v", err)
		}
		defer raw.Close()
		if _, ok := raw.(*goredis.Client); !ok {
			t.Fatalf("standalone client type = %T", raw)
		}
	})

	t.Run("sentinel options and client type", func(t *testing.T) {
		addrs := []string{"10.0.0.1:26379", "10.0.0.2:26379"}
		cfg := ConnectionConfig{
			Mode:          "sentinel",
			Addrs:         append([]string(nil), addrs...),
			MasterName:    "mymaster",
			Username:      "user",
			Password:      "pass",
			DB:            2,
			PoolSize:      8,
			DialTimeout:   time.Second,
			ReadTimeout:   2 * time.Second,
			WriteTimeout:  3 * time.Second,
			SlowThreshold: 40 * time.Millisecond,
		}
		opt := failoverOptions(cfg)
		if opt.MasterName != "mymaster" || !reflect.DeepEqual(opt.SentinelAddrs, addrs) ||
			opt.Username != "user" || opt.Password != "pass" || opt.DB != 2 ||
			opt.PoolSize != 8 || opt.DialTimeout != time.Second ||
			opt.ReadTimeout != 2*time.Second || opt.WriteTimeout != 3*time.Second {
			t.Fatalf("failover options = %+v", opt)
		}
		raw, err := newRawClient(cfg)
		if err != nil {
			t.Fatalf("newRawClient = %v", err)
		}
		defer raw.Close()
		if _, ok := raw.(*goredis.Client); !ok {
			t.Fatalf("sentinel client type = %T", raw)
		}
	})

	t.Run("cluster options and client type", func(t *testing.T) {
		addrs := []string{"10.0.0.1:6379", "10.0.0.2:6379", "10.0.0.3:6379"}
		cfg := ConnectionConfig{
			Mode:          "cluster",
			Addrs:         append([]string(nil), addrs...),
			Username:      "user",
			Password:      "pass",
			DB:            0,
			PoolSize:      6,
			DialTimeout:   time.Second,
			ReadTimeout:   2 * time.Second,
			WriteTimeout:  3 * time.Second,
			SlowThreshold: 40 * time.Millisecond,
		}
		opt := clusterOptions(cfg)
		if !reflect.DeepEqual(opt.Addrs, addrs) || opt.Username != "user" || opt.Password != "pass" ||
			opt.PoolSize != 6 || opt.DialTimeout != time.Second ||
			opt.ReadTimeout != 2*time.Second || opt.WriteTimeout != 3*time.Second {
			t.Fatalf("cluster options = %+v", opt)
		}
		raw, err := newRawClient(cfg)
		if err != nil {
			t.Fatalf("newRawClient = %v", err)
		}
		defer raw.Close()
		if _, ok := raw.(*goredis.ClusterClient); !ok {
			t.Fatalf("cluster client type = %T", raw)
		}
	})

	t.Run("sentinel integration", func(t *testing.T) {
		addrs := strings.TrimSpace(os.Getenv("TEST_REDIS_SENTINEL_ADDRS"))
		master := strings.TrimSpace(os.Getenv("TEST_REDIS_SENTINEL_MASTER"))
		if addrs == "" || master == "" {
			t.Skip("TEST_REDIS_SENTINEL_ADDRS / TEST_REDIS_SENTINEL_MASTER not set")
		}
		cfg := Config{
			Default: "default",
			Connections: map[string]ConnectionConfig{
				"default": {
					Mode:          "sentinel",
					Addrs:         splitList(addrs),
					MasterName:    master,
					DB:            0,
					PoolSize:      10,
					DialTimeout:   5 * time.Second,
					ReadTimeout:   3 * time.Second,
					WriteTimeout:  3 * time.Second,
					SlowThreshold: 50 * time.Millisecond,
				},
			},
		}
		mgr, err := Open(context.Background(), cfg, nil)
		if err != nil {
			t.Fatalf("Open sentinel = %v", err)
		}
		defer mgr.Close()
		if err := mgr.Default().Ping(context.Background()); err != nil {
			t.Fatalf("Ping sentinel = %v", err)
		}
	})

	t.Run("cluster integration", func(t *testing.T) {
		addrs := strings.TrimSpace(os.Getenv("TEST_REDIS_CLUSTER_ADDRS"))
		if addrs == "" {
			t.Skip("TEST_REDIS_CLUSTER_ADDRS not set")
		}
		cfg := Config{
			Default: "default",
			Connections: map[string]ConnectionConfig{
				"default": {
					Mode:          "cluster",
					Addrs:         splitList(addrs),
					DB:            0,
					PoolSize:      10,
					DialTimeout:   5 * time.Second,
					ReadTimeout:   3 * time.Second,
					WriteTimeout:  3 * time.Second,
					SlowThreshold: 50 * time.Millisecond,
				},
			},
		}
		mgr, err := Open(context.Background(), cfg, nil)
		if err != nil {
			t.Fatalf("Open cluster = %v", err)
		}
		defer mgr.Close()
		if err := mgr.Default().Ping(context.Background()); err != nil {
			t.Fatalf("Ping cluster = %v", err)
		}
	})
}
