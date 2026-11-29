package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"strings"
	"time"
)

// TOTP (RFC 6238) for the superusers' second factor: HMAC-SHA1, 6 digits, 30-second steps, and a
// window of one step either side for clock drift.
const (
	totpPeriod = 30 * time.Second
	totpDigits = 6
	totpWindow = 1
)

var b32 = base32.StdEncoding.WithPadding(base32.NoPadding)

// newTOTPSecret returns a fresh random secret, base32 encoded, as authenticator apps expect it.
func newTOTPSecret() (string, error) {
	raw := make([]byte, 20)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return b32.EncodeToString(raw), nil
}

// totpAt returns the code for one time step (RFC 4226 HOTP over the step counter).
func totpAt(key []byte, step int64) string {
	var counter [8]byte
	binary.BigEndian.PutUint64(counter[:], uint64(step))
	mac := hmac.New(sha1.New, key)
	mac.Write(counter[:])
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 0x0f
	value := binary.BigEndian.Uint32(sum[offset:offset+4]) & 0x7fffffff
	mod := uint32(1)
	for i := 0; i < totpDigits; i++ {
		mod *= 10
	}
	return fmt.Sprintf("%0*d", totpDigits, value%mod)
}

// verifyTOTP checks a code against the secret at time now. It returns the step it matched. A step
// at or before lastStep is refused, so a code works once.
func verifyTOTP(secret string, code string, now time.Time, lastStep int64) (int64, bool) {
	key, err := b32.DecodeString(strings.ToUpper(strings.TrimSpace(secret)))
	if err != nil || len(code) != totpDigits {
		return 0, false
	}
	current := now.Unix() / int64(totpPeriod.Seconds())
	for d := -totpWindow; d <= totpWindow; d++ {
		step := current + int64(d)
		if step <= lastStep {
			continue
		}
		if hmac.Equal([]byte(totpAt(key, step)), []byte(code)) {
			return step, true
		}
	}
	return 0, false
}

// otpauthURI is the address an authenticator app reads the secret from.
func otpauthURI(username, secret string) string {
	return fmt.Sprintf("otpauth://totp/Lipstick:%s?secret=%s&issuer=Lipstick&algorithm=SHA1&digits=%d&period=%d",
		username, secret, totpDigits, int(totpPeriod.Seconds()))
}

// TOTPCode returns the authenticator code of a secret at the given time. The server never needs it
// for a login; it exists so that tests, and tools that test the setup, can act as the authenticator app.
func TOTPCode(secret string, at time.Time) (string, error) {
	key, err := b32.DecodeString(strings.ToUpper(strings.TrimSpace(secret)))
	if err != nil {
		return "", err
	}
	return totpAt(key, at.Unix()/int64(totpPeriod.Seconds())), nil
}
