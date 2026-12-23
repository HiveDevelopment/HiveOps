package iw4x

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"
)

func TestQuerySimulator(t *testing.T) {
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	done := make(chan error, 1)
	go func() {
		buffer := make([]byte, 1024)
		n, addr, e := conn.ReadFrom(buffer)
		if e != nil {
			done <- e
			return
		}
		challenge := strings.TrimPrefix(string(buffer[:n]), "\xff\xff\xff\xffgetinfo\n")
		_, e = conn.WriteTo([]byte("\xff\xff\xff\xffinfoResponse\n\\gamename\\IW4\\challenge\\wrong\\mapname\\mp_rust"), addr)
		if e == nil {
			_, e = conn.WriteTo([]byte("\xff\xff\xff\xffinfoResponse\n\\gamename\\IW4\\challenge\\"+challenge+"\\mapname\\mp_rust\\clients\\4"), addr)
		}
		done <- e
	}()
	info, err := QueryInfo(context.Background(), conn.LocalAddr().String())
	if err != nil || info["mapname"] != "mp_rust" {
		t.Fatalf("query %v %v", info, err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
func TestMalformedInfoAndCancellation(t *testing.T) {
	for _, packet := range []string{"garbage", "\xff\xff\xff\xffinfoResponse\n\\challenge\\ok\\gamename\\IW4\\gamename\\IW4", "\xff\xff\xff\xffinfoResponse\n\\challenge\\wrong\\gamename\\IW4", "\xff\xff\xff\xffinfoResponse\n\\challenge\\ok\\gamename\\IW4\\dangling"} {
		if _, err := ParseInfo([]byte(packet), "ok"); err == nil {
			t.Fatalf("malformed accepted %q", packet)
		}
	}
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := QueryInfo(ctx, conn.LocalAddr().String()); err == nil {
		t.Fatal("timeout ignored")
	}
	if time.Since(start) > time.Second {
		t.Fatal("cancellation too slow")
	}
}
func FuzzInfo(f *testing.F) {
	f.Add([]byte("\xff\xff\xff\xffinfoResponse\n\\gamename\\IW4\\challenge\\ok"))
	f.Fuzz(func(t *testing.T, b []byte) { _, _ = ParseInfo(b, "ok") })
}
