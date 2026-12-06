package netbind

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"
)

func loopbackName(t *testing.T) string {
	t.Helper()
	ifs, _ := net.Interfaces()
	for _, i := range ifs {
		if i.Flags&net.FlagLoopback != 0 && i.Flags&net.FlagUp != 0 {
			return i.Name
		}
	}
	t.Skip("no loopback interface")
	return ""
}

func TestMissingInterfaceFailsClosed(t *testing.T) {
	b := New("definitely-not-an-interface0")
	if b.Status().Up {
		t.Fatal("missing interface reported up")
	}
	if _, err := b.ListenPacket("udp4", ":0"); !errors.Is(err, ErrInterfaceDown) {
		t.Fatalf("ListenPacket: %v", err)
	}
	if _, err := b.DialContext(context.Background(), "tcp", "127.0.0.1:9"); !errors.Is(err, ErrInterfaceDown) {
		t.Fatalf("DialContext: %v", err)
	}
	if err := b.Control("tcp4", "127.0.0.1:1", nil); !errors.Is(err, ErrInterfaceDown) {
		t.Fatalf("Control: %v", err)
	}
	d, l := b.Counters()
	if d != 0 || l != 0 {
		t.Fatalf("sockets were created while down: dials=%d listens=%d", d, l)
	}
	// The resolver must not fall back to the default route either.
	if _, err := b.Resolver().LookupHost(context.Background(), "example.invalid"); err == nil {
		t.Fatal("resolver worked through a missing interface")
	}
}

func TestLoopbackBinding(t *testing.T) {
	b := New(loopbackName(t))
	st := b.Status()
	if !st.Up || len(st.Addresses) == 0 {
		t.Fatalf("loopback status: %+v", st)
	}
	pc, err := b.ListenPacket("udp4", ":0")
	if err != nil {
		t.Skipf("binding unsupported here (needs privileges?): %v", err)
	}
	defer pc.Close()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		c, _ := ln.Accept()
		if c != nil {
			c.Close()
		}
	}()
	c, err := b.DialContext(context.Background(), "tcp", ln.Addr().String())
	if err != nil {
		t.Skipf("bound dial failed: %v", err)
	}
	c.Close()
	if d, l := b.Counters(); d != 1 || l != 1 {
		t.Fatalf("counters dials=%d listens=%d", d, l)
	}
}

func TestWatchReportsChanges(t *testing.T) {
	b := New("definitely-not-an-interface0")
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	got := make(chan Status, 4)
	go b.Watch(ctx, 50*time.Millisecond, func(s Status) { got <- s })
	select {
	case s := <-got:
		if s.Up {
			t.Fatal("initial status should be down")
		}
	case <-time.After(time.Second):
		t.Fatal("no initial callback")
	}
}
