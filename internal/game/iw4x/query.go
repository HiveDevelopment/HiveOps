package iw4x

import (
	"bytes"
	"context"
	"errors"
	"net"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/HiveSoftware/HiveOps/internal/security"
)

const MaxPacketBytes = 16 * 1024

// QueryInfo sends one read-only, challenge-correlated query. Connected UDP
// filters unrelated peer addresses. No credential or mutating command is sent.
func QueryInfo(ctx context.Context, endpoint string) (map[string]string, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(ctx, "udp", endpoint)
	if err != nil {
		return nil, errors.New("server address unavailable")
	}
	defer conn.Close()
	deadline, _ := ctx.Deadline()
	if err := conn.SetDeadline(deadline); err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	challenge := security.Token()
	if _, err := conn.Write([]byte("\xff\xff\xff\xffgetinfo\n" + challenge)); err != nil {
		return nil, errors.New("server query send failed")
	}
	buffer := make([]byte, MaxPacketBytes+1)
	// Bound work even if a peer floods mismatched packets.
	for range 8 {
		n, err := conn.Read(buffer)
		if err != nil {
			return nil, errors.New("server query timed out or failed")
		}
		if n > MaxPacketBytes {
			continue
		}
		info, err := ParseInfo(buffer[:n], challenge)
		if err == nil {
			return info, nil
		}
	}
	return nil, errors.New("server returned no valid correlated response")
}

func ParseInfo(packet []byte, challenge string) (map[string]string, error) {
	prefix := []byte("\xff\xff\xff\xffinfoResponse")
	if len(packet) > MaxPacketBytes || !bytes.HasPrefix(packet, prefix) || len(packet) <= len(prefix) {
		return nil, errors.New("invalid info packet")
	}
	separator := packet[len(prefix)]
	if separator != '\n' && separator != ' ' {
		return nil, errors.New("invalid info separator")
	}
	payload := strings.TrimRight(string(packet[len(prefix)+1:]), "\x00\r\n")
	if !utf8.ValidString(payload) || !strings.HasPrefix(payload, "\\") {
		return nil, errors.New("invalid info string")
	}
	parts := strings.Split(payload[1:], "\\")
	if len(parts)%2 != 0 || len(parts) > 256 {
		return nil, errors.New("invalid info field count")
	}
	info := make(map[string]string, len(parts)/2)
	for i := 0; i < len(parts); i += 2 {
		key, value := parts[i], parts[i+1]
		if key == "" || len(key) > 64 || len(value) > 2048 || strings.ContainsAny(key+value, "\x00\r\n") {
			return nil, errors.New("invalid info field")
		}
		if _, exists := info[key]; exists {
			return nil, errors.New("duplicate info field")
		}
		info[key] = value
	}
	if info["challenge"] != challenge {
		return nil, errors.New("challenge mismatch")
	}
	if info["gamename"] != "IW4" {
		return nil, errors.New("unsupported game response")
	}
	// Return an allowlist, rather than exposing arbitrary server-supplied values.
	result := make(map[string]string)
	for _, key := range []string{"gamename", "hostname", "gametype", "mapname", "clients", "bots", "sv_maxclients", "version", "protocol"} {
		if v, ok := info[key]; ok {
			result[key] = v
		}
	}
	return result, nil
}
