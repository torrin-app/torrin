package download

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestReadBodyDeadlineFreesStalledConn(t *testing.T) {
	old := opDeadline
	opDeadline = 50 * time.Millisecond
	defer func() { opDeadline = old }()

	server := newMockNNTPServer(t)
	host, port := server.addr()
	pool, err := NewPool(Credentials{Host: host, Port: port, Username: "alice", Password: "secret", MaxConns: 1})
	if err != nil {
		server.close(t)
		t.Fatal(err)
	}
	defer func() {
		pool.Close()
		server.close(t)
	}()
	conn, err := pool.Get(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if _, err := readBody(context.Background(), conn, "part-hang"); err == nil {
		t.Fatal("a stalled read must return an error, not hang")
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("read deadline not honored, took %v", elapsed)
	}
	conn.Close()
	pool.Put(conn)
}

func TestReadBodyCancelReturnsCtxErr(t *testing.T) {
	server := newMockNNTPServer(t)
	host, port := server.addr()
	pool, err := NewPool(Credentials{Host: host, Port: port, Username: "alice", Password: "secret", MaxConns: 1})
	if err != nil {
		server.close(t)
		t.Fatal(err)
	}
	defer func() {
		pool.Close()
		server.close(t)
	}()
	conn, err := pool.Get(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	type res struct {
		data []byte
		err  error
	}
	done := make(chan res, 1)
	go func() {
		data, err := readBody(ctx, conn, "part-slow")
		done <- res{data, err}
	}()
	time.Sleep(20 * time.Millisecond)
	cancel()
	select {
	case r := <-done:
		if !errors.Is(r.err, context.Canceled) {
			t.Fatalf("want context.Canceled, got data=%q err=%v", r.data, r.err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("readBody hung after cancel")
	}
	pool.Put(conn)
}
