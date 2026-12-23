package rcon

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/x509"
	"encoding/binary"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"net"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const MaxOutputBytes = 64 * 1024
const MaxResponsePackets = 32

type Credential struct {
	Transport string
	Secret    []byte
}
type Reply struct {
	State      string `json:"state"`
	Detail     string `json:"detail"`
	Output     string `json:"output,omitempty"`
	Packets    int    `json:"packets"`
	Limited    bool   `json:"limited"`
	DurationMS int64  `json:"duration_ms"`
	// FirstAnswer is the round trip; DurationMS also covers waiting for more.
	FirstAnswer time.Duration `json:"-"`
}

func PrivateKey(secret []byte) (*rsa.PrivateKey, error) {
	der := secret
	if block, rest := pem.Decode(secret); block != nil {
		if len(bytes.TrimSpace(rest)) != 0 {
			return nil, errors.New("provide one RSA private key")
		}
		der = block.Bytes
	}
	key, err := x509.ParsePKCS1PrivateKey(der)
	if err != nil {
		value, e := x509.ParsePKCS8PrivateKey(der)
		if e != nil {
			return nil, errors.New("invalid RSA private key; provide PKCS#1 or PKCS#8 PEM/DER")
		}
		var ok bool
		key, ok = value.(*rsa.PrivateKey)
		if !ok {
			return nil, errors.New("an RSA private key is required")
		}
	}
	if key.N.BitLen() < 2048 || key.N.BitLen() > 4096 || key.E != 65537 {
		return nil, errors.New("RSA keys must be 2048-4096 bits with exponent 65537")
	}
	if err := key.Validate(); err != nil {
		return nil, errors.New("invalid RSA private key")
	}
	return key, nil
}
func ValidateCredential(c Credential) ([]byte, string, error) {
	switch c.Transport {
	case "legacy":
		if len(c.Secret) == 0 || len(c.Secret) > 128 {
			return nil, "", errors.New("legacy password must be 1-128 printable non-space ASCII bytes")
		}
		for _, b := range c.Secret {
			if b < 33 || b > 126 || b == '"' {
				return nil, "", errors.New("legacy password cannot contain whitespace, quotes or non-ASCII bytes")
			}
		}
		return bytes.Clone(c.Secret), "", nil
	case "safe":
		key, err := PrivateKey(c.Secret)
		if err != nil {
			return nil, "", err
		}
		public := x509.MarshalPKCS1PublicKey(&key.PublicKey)
		hash := sha256.Sum256(public)
		return x509.MarshalPKCS1PrivateKey(key), hex.EncodeToString(hash[:]), nil
	default:
		return nil, "", errors.New("transport must be safe or legacy")
	}
}

func Packet(c Credential, command string) ([]byte, error) {
	if len(command) == 0 || len(command) > 512 || strings.ContainsAny(command, "\x00\r\n;") {
		return nil, errors.New("invalid compiled RCON command")
	}
	if c.Transport == "legacy" {
		if _, _, err := ValidateCredential(c); err != nil {
			return nil, err
		}
		packet := append([]byte("\xff\xff\xff\xffrcon\n"), c.Secret...)
		packet = append(packet, ' ')
		return append(packet, command...), nil
	}
	if c.Transport != "safe" {
		return nil, errors.New("unsupported RCON transport")
	}
	key, err := PrivateKey(c.Secret)
	if err != nil {
		return nil, err
	}
	hash := sha512.Sum512([]byte(command))
	signature, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA512, hash[:])
	if err != nil {
		return nil, errors.New("cannot sign RCON directive")
	}
	// Pinned rcon.proto: bytes command=1; bytes signature=2.
	packet := []byte("\xff\xff\xff\xffrconSafe\n")
	packet = append(packet, 0x0a)
	packet = binary.AppendUvarint(packet, uint64(len(command)))
	packet = append(packet, command...)
	packet = append(packet, 0x12)
	packet = binary.AppendUvarint(packet, uint64(len(signature)))
	return append(packet, signature...), nil
}

// Exchange makes exactly one send attempt, on its own connected UDP socket.
// There is no response identifier or definitive completion marker in print
// packets, so collected text never establishes a verified game-side outcome.
func Exchange(ctx context.Context, endpoint string, credential Credential, command string, timeout time.Duration) Reply {
	start := time.Now()
	result := Reply{State: "not_sent", Detail: "RCON request was not sent"}
	finish := func() Reply { result.DurationMS = time.Since(start).Milliseconds(); return result }
	packet, err := Packet(credential, command)
	if err != nil {
		result.Detail = "RCON credential or directive is invalid"
		return finish()
	}
	defer clear(packet)
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if ctx.Err() != nil {
		return finish()
	}
	connection, err := (&net.Dialer{}).DialContext(ctx, "udp4", endpoint)
	if err != nil {
		result.Detail = "RCON endpoint unavailable; no request sent"
		return finish()
	}
	defer connection.Close()
	deadline, _ := ctx.Deadline()
	if err := connection.SetDeadline(deadline); err != nil {
		return finish()
	}
	stop := context.AfterFunc(ctx, func() { connection.Close() })
	defer stop()
	if ctx.Err() != nil {
		return finish()
	}
	// From this point, a network or cancellation error cannot prove non-execution.
	result.State = "unknown"
	result.Detail = "No valid response received; execution is uncertain. No automatic retry was attempted."
	sent := time.Now()
	if _, err := connection.Write(packet); err != nil {
		return finish()
	}
	output := make([]byte, 0, 4096)
	buffer := make([]byte, 65508)
	for received := 0; received < MaxResponsePackets; received++ {
		n, err := connection.Read(buffer)
		if err != nil {
			break
		}
		body, valid := printBody(buffer[:n])
		if !valid {
			continue
		}
		if result.Packets++; result.Packets == 1 {
			result.FirstAnswer = max(time.Since(sent), 1)
		}
		remaining := MaxOutputBytes - len(output)
		if len(body) > remaining {
			output = append(output, body[:remaining]...)
			result.Limited = true
			break
		}
		output = append(output, body...)
		result.State = "response_received"
		result.Detail = "Response received; game-side success and response completeness are not independently verified"
		quiet := time.Now().Add(200 * time.Millisecond)
		if deadline.Before(quiet) {
			quiet = deadline
		}
		if err := connection.SetReadDeadline(quiet); err != nil {
			break
		}
		if received == MaxResponsePackets-1 {
			result.Limited = true
		}
	}
	if result.Packets > 0 {
		result.State = "response_received"
		result.Detail = "Response received; game-side success and response completeness are not independently verified"
	}
	text := string(output)
	if credential.Transport == "legacy" && len(credential.Secret) > 0 {
		text = strings.ReplaceAll(text, string(credential.Secret), "[redacted]")
	}
	result.Output = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, strings.ToValidUTF8(text, "�"))
	if len(result.Output) > MaxOutputBytes {
		result.Limited = true
		result.Output = result.Output[:MaxOutputBytes]
		for !utf8.ValidString(result.Output) {
			result.Output = result.Output[:len(result.Output)-1]
		}
	}
	return finish()
}
func printBody(packet []byte) ([]byte, bool) {
	prefix := []byte("\xff\xff\xff\xffprint")
	if !bytes.HasPrefix(packet, prefix) || len(packet) <= len(prefix) {
		return nil, false
	}
	separator := packet[len(prefix)]
	if separator != '\n' && separator != ' ' {
		return nil, false
	}
	return bytes.TrimRight(packet[len(prefix)+1:], "\x00"), true
}
