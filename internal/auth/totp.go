package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"net/url"
	"strings"
	"time"
)

const (
	totpPeriodSec = 30
	totpDigits    = 6
)

var totpBase32 = base32.StdEncoding.WithPadding(base32.NoPadding)

// GenerateTOTPSecret generates a 160-bit Base32 RFC 6238 TOTP secret.
func GenerateTOTPSecret() (string, error) {
	var raw [20]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return totpBase32.EncodeToString(raw[:]), nil
}

// FormatTOTPURI builds an otpauth://totp/ URI for authenticator apps.
func FormatTOTPURI(issuer, account, secret string) string {
	issuer = strings.TrimSpace(issuer)
	if issuer == "" {
		issuer = "RelayMux"
	}
	label := url.PathEscape(issuer + ":" + account)
	q := url.Values{}
	q.Set("secret", secret)
	q.Set("issuer", issuer)
	q.Set("algorithm", "SHA1")
	q.Set("digits", "6")
	q.Set("period", "30")
	return fmt.Sprintf("otpauth://totp/%s?%s", label, q.Encode())
}

// GenerateTOTPCode computes the 6-digit RFC 6238 TOTP code at the specified timestamp.
func GenerateTOTPCode(secret string, at time.Time) (string, error) {
	key, err := totpBase32.DecodeString(strings.ToUpper(strings.TrimSpace(secret)))
	if err != nil || len(key) < 10 {
		return "", fmt.Errorf("invalid totp secret")
	}
	counter := uint64(at.UTC().Unix() / totpPeriodSec)
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], counter)
	mac := hmac.New(sha1.New, key)
	mac.Write(msg[:])
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 0x0F
	binCode := (uint32(sum[offset]&0x7F) << 24) |
		(uint32(sum[offset+1]) << 16) |
		(uint32(sum[offset+2]) << 8) |
		uint32(sum[offset+3])
	code := binCode % 1_000_000
	return fmt.Sprintf("%06d", code), nil
}

// VerifyTOTPCode verifies a 6-digit TOTP code in the accepted time window.
func VerifyTOTPCode(secret, provided string, now time.Time) bool {
	_, ok := VerifyTOTPCodeStep(secret, provided, now)
	return ok
}

// VerifyTOTPCodeStep returns the newest matching step after comparing all three candidates.
func VerifyTOTPCodeStep(secret, provided string, now time.Time) (int64, bool) {
	provided = strings.TrimSpace(provided)
	if len(provided) != totpDigits {
		return 0, false
	}
	var matchedStep int64
	var matched int
	for _, skew := range []int64{-1, 0, 1} {
		t := now.UTC().Add(time.Duration(skew*totpPeriodSec) * time.Second)
		expected, err := GenerateTOTPCode(secret, t)
		if err != nil {
			return 0, false
		}
		equal := subtle.ConstantTimeCompare([]byte(provided), []byte(expected))
		mask := -int64(equal)
		matchedStep = (matchedStep &^ mask) | ((t.Unix() / totpPeriodSec) & mask)
		matched |= equal
	}
	return matchedStep, matched == 1
}
