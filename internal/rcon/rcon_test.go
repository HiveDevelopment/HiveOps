package rcon

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha512"
	"crypto/x509"
	"encoding/binary"
	"errors"
	"net"
	"strings"
	"testing"
	"time"
)

func TestTypedPolicyAndShadow(t *testing.T) {
	for _, r := range []Request{{Action: "exec"}, {Action: "status", Message: "map mp_rust"}, {Action: "say", Message: "hi;quit"}, {Action: "say", Message: "$test"}, {Action: "say", Message: "x\ny"}, {Action: "map", Map: "../x"}} {
		if _, err := Compile(r); err == nil {
			t.Fatalf("accepted %+v", r)
		}
	}
	for _, r := range []Request{{Action: "say", Message: "Hello players"}, {Action: "map", Map: "mp_rust"}} {
		d, err := Compile(r)
		if err != nil {
			t.Fatal(err)
		}
		if !errors.Is(Authorize(d, true, true, true), ErrShadow) {
			t.Fatal("shadow bypass")
		}
		if !errors.Is(Authorize(d, false, false, true), ErrControlDisabled) {
			t.Fatal("server control bypass")
		}
		if Authorize(d, false, true, false) == nil {
			t.Fatal("confirmation bypass")
		}
		if err = Authorize(d, false, true, true); err != nil {
			t.Fatal(err)
		}
	}
	status, _ := Compile(Request{Action: "status"})
	if err := Authorize(status, true, false, false); err != nil {
		t.Fatal(err)
	}
}

// Interoperability check against the inspected protobuf and standard RSA signature format.
func TestSafePacketFormat(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	canonical, fingerprint, err := ValidateCredential(Credential{Transport: "safe", Secret: der})
	if err != nil || len(fingerprint) != 64 {
		t.Fatal(err)
	}
	packet, err := Packet(Credential{Transport: "safe", Secret: canonical}, "status")
	if err != nil {
		t.Fatal(err)
	}
	prefix := []byte("\xff\xff\xff\xffrconSafe\n\x0a")
	if !bytes.HasPrefix(packet, prefix) {
		t.Fatal("framing")
	}
	body := packet[len(prefix):]
	n, k := binary.Uvarint(body)
	if k <= 0 || n != 6 {
		t.Fatal("command length")
	}
	body = body[k:]
	command := body[:n]
	body = body[n:]
	if body[0] != 0x12 {
		t.Fatal("signature field")
	}
	body = body[1:]
	size, k := binary.Uvarint(body)
	if k <= 0 || int(size) != len(body[k:]) {
		t.Fatal("signature length")
	}
	digest := sha512.Sum512(command)
	if err = rsa.VerifyPKCS1v15(&key.PublicKey, crypto.SHA512, digest[:], body[k:]); err != nil {
		t.Fatal(err)
	}
}

func TestUDPExchangeSingleSend(t *testing.T) {
	for _, reply := range []bool{true, false} {
		t.Run(map[bool]string{true: "response", false: "silence"}[reply], func(t *testing.T) {
			socket, err := net.ListenPacket("udp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer socket.Close()
			packets := make(chan string, 4)
			done := make(chan struct{})
			defer func() { socket.Close(); <-done }()
			go func() {
				defer close(done)
				buffer := make([]byte, 65535)
				for {
					n, peer, e := socket.ReadFrom(buffer)
					if e != nil {
						return
					}
					packets <- string(buffer[:n])
					if reply {
						socket.WriteTo([]byte("\xff\xff\xff\xffprint\nhello fixture-secret\x1b"), peer)
						socket.WriteTo([]byte("\xff\xff\xff\xffprint\n world"), peer)
					}
				}
			}()
			result := Exchange(context.Background(), socket.LocalAddr().String(), Credential{Transport: "legacy", Secret: []byte("fixture-secret")}, "status", 300*time.Millisecond)
			if got := <-packets; got != "\xff\xff\xff\xffrcon\nfixture-secret status" {
				t.Fatal("wire format")
			}
			if reply {
				if result.State != "response_received" || result.Packets != 2 || strings.Contains(result.Output, "fixture-secret") || strings.Contains(result.Output, "\x1b") {
					t.Fatalf("reply %+v", result)
				}
			} else if result.State != "unknown" {
				t.Fatal(result)
			}
			select {
			case <-packets:
				t.Fatal("automatic resend")
			default:
			}
		})
	}
}

func TestExchangeCancellationBeforeSend(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r := Exchange(ctx, "127.0.0.1:1", Credential{Transport: "legacy", Secret: []byte("fixture")}, "status", time.Second)
	if r.State != "not_sent" {
		t.Fatal(r)
	}
}

func TestResponseLimits(t *testing.T) {
	socket, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer socket.Close()
	done := make(chan struct{})
	go func() {
		defer close(done)
		buffer := make([]byte, 8192)
		socket.SetReadDeadline(time.Now().Add(time.Second))
		_, peer, e := socket.ReadFrom(buffer)
		if e != nil {
			return
		}
		payload := append([]byte("\xff\xff\xff\xffprint\n"), bytes.Repeat([]byte("x"), 40000)...)
		socket.WriteTo(payload, peer)
		socket.WriteTo(payload, peer)
	}()
	result := Exchange(context.Background(), socket.LocalAddr().String(), Credential{Transport: "legacy", Secret: []byte("fixture")}, "status", time.Second)
	<-done
	if result.State != "response_received" || !result.Limited || len(result.Output) != MaxOutputBytes {
		t.Fatal("output not bounded", result.State, result.Limited, len(result.Output))
	}
}

func TestSchedulerParallelPeersAndQueuedCancellation(t *testing.T) {
	s := NewScheduler(context.Background(), 2, 4, time.Millisecond)
	defer s.Close()
	starts := make(chan string, 4)
	ends := make(chan string, 4)
	add := func(id, peer string) {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		job := &task{id: id, server: "s", peer: peer, ctx: ctx, cancel: cancel, run: func(ctx context.Context) Reply { starts <- id; <-ctx.Done(); return Reply{State: "unknown"} }, finish: func(r Reply) { ends <- id + ":" + r.State }}
		if err := s.Enqueue(job, func() error { return nil }); err != nil {
			cancel()
			t.Fatal(err)
		}
	}
	add("a", "peer-a")
	add("b", "peer-b")
	for range 2 {
		select {
		case <-starts:
		case <-time.After(time.Second):
			t.Fatal("independent peers did not dispatch concurrently")
		}
	}
	add("queued", "peer-a")
	if !s.Cancel("s", "queued") {
		t.Fatal("cancel rejected")
	}
	select {
	case got := <-ends:
		if got != "queued:cancelled" {
			t.Fatal(got)
		}
	case <-time.After(time.Second):
		t.Fatal("queued cancellation stalled")
	}
	select {
	case got := <-starts:
		t.Fatal("same-peer overlap or cancelled dispatch", got)
	default:
	}
	s.Close()
}

func TestSchedulerPersistenceBeforePublication(t *testing.T) {
	s := NewScheduler(context.Background(), 1, 1, time.Millisecond)
	defer s.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ran := make(chan struct{}, 1)
	job := &task{id: "failure", server: "s", peer: "p", ctx: ctx, cancel: cancel, run: func(context.Context) Reply { ran <- struct{}{}; return Reply{} }, finish: func(Reply) {}}
	err := s.Enqueue(job, func() error { return errors.New("fixture persistence failure") })
	if err == nil {
		t.Fatal("failed intent accepted")
	}
	if status := s.Snapshot("s"); status.Queued != 0 || status.Running != 0 {
		t.Fatal(status)
	}
	select {
	case <-ran:
		t.Fatal("unrecorded command dispatched")
	default:
	}
}

func TestSchedulerPriorityCapacityAndCancellation(t *testing.T) {
	s := NewScheduler(context.Background(), 1, 2, time.Millisecond)
	defer s.Close()
	started := make(chan string, 8)
	release := make(chan struct{})
	finished := make(chan string, 8)
	add := func(id string, priority int, block bool) error {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second*3)
		job := &task{id: id, server: "s", peer: "p", priority: priority, ctx: ctx, cancel: cancel, run: func(ctx context.Context) Reply {
			started <- id
			if block {
				select {
				case <-release:
				case <-ctx.Done():
				}
			}
			return Reply{State: "response_received"}
		}, finish: func(Reply) { finished <- id }}
		err := s.Enqueue(job, func() error { return nil })
		if err != nil {
			cancel()
		}
		return err
	}
	if err := add("first", 40, true); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("no dispatch")
	}
	if err := add("low", 40, false); err != nil {
		t.Fatal(err)
	}
	if err := add("high", 10, false); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(add("overflow", 1, false), ErrFull) {
		t.Fatal("queue limit bypass")
	}
	close(release)
	for _, want := range []string{"high", "low"} {
		select {
		case got := <-started:
			if got != want {
				t.Fatalf("got %s want %s", got, want)
			}
		case <-time.After(time.Second):
			t.Fatal("dispatch stalled")
		}
	}
	for range 3 {
		select {
		case <-finished:
		case <-time.After(time.Second):
			t.Fatal("completion stalled")
		}
	}
}
