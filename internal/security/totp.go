package security

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// Authenticator codes follow RFC 6238 with the values every common app uses:
// SHA-1, six digits and 30 seconds.
const totpPeriod = 30

var totpText = base32.StdEncoding.WithPadding(base32.NoPadding)

// NewTOTPSecret returns 160 random bits, the size RFC 4226 recommends.
func NewTOTPSecret() string {
	b := make([]byte, 20)
	rand.Read(b)
	return totpText.EncodeToString(b)
}

func totpAt(secret []byte, step int64) string {
	mac := hmac.New(sha1.New, secret)
	var counter [8]byte
	binary.BigEndian.PutUint64(counter[:], uint64(step))
	mac.Write(counter[:])
	sum := mac.Sum(nil)
	at := sum[len(sum)-1] & 15
	return fmt.Sprintf("%06d", (binary.BigEndian.Uint32(sum[at:at+4])&0x7fffffff)%1000000)
}

// CheckTOTP accepts the current code and one on either side for clock drift. The
// returned step lets the caller refuse a code that was already used.
func CheckTOTP(secret, code string, now time.Time) (step int64, ok bool) {
	key, err := totpText.DecodeString(secret)
	code = strings.ReplaceAll(strings.TrimSpace(code), " ", "")
	if err != nil || len(key) < 16 || len(code) != 6 {
		return 0, false
	}
	current := now.Unix() / totpPeriod
	for _, candidate := range []int64{current - 1, current, current + 1} {
		if subtle.ConstantTimeCompare([]byte(totpAt(key, candidate)), []byte(code)) == 1 {
			step, ok = candidate, true
		}
	}
	return step, ok
}

// TOTPAddress is what authenticator apps read from a QR code.
func TOTPAddress(issuer, account, secret string) string {
	issuer = strings.ReplaceAll(issuer, ":", " ")
	q := url.Values{"secret": {secret}, "issuer": {issuer}, "algorithm": {"SHA1"}, "digits": {"6"}, "period": {"30"}}
	return "otpauth://totp/" + url.PathEscape(issuer+":"+account) + "?" + strings.ReplaceAll(q.Encode(), "+", "%20")
}

// NewBackupCodes returns codes with 48 random bits each and what to store.
func NewBackupCodes(account string, count int) (codes, hashes []string) {
	for range count {
		b := make([]byte, 7)
		rand.Read(b)
		text := hex.EncodeToString(b)[:12]
		codes = append(codes, text[:6]+"-"+text[6:])
		hashes = append(hashes, BackupCodeHash(account, text))
	}
	return codes, hashes
}

func BackupCodeHash(account, code string) string {
	code = strings.ToLower(strings.NewReplacer("-", "", " ", "").Replace(code))
	return HashToken("backup-code\x00" + account + "\x00" + code)
}
