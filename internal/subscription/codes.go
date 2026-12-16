package subscription

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
)

const crockfordAlphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

var crockfordValid = func() [256]bool {
	var t [256]bool
	for i := 0; i < len(crockfordAlphabet); i++ {
		t[crockfordAlphabet[i]] = true
	}
	return t
}()

// GenerateRedeemCode mints an 80-bit cryptographically random Crockford Base32 code
// formatted as RMX-XXXX-XXXX-XXXX-XXXX, returning plaintext, SHA-256 hex hash, and display hint.
func GenerateRedeemCode() (plain, hash, hint string, err error) {
	var raw [10]byte // 80 bits = 16 * 5-bit Base32 symbols
	if _, err := rand.Read(raw[:]); err != nil {
		return "", "", "", err
	}
	var syms [16]byte
	// Encode 10 bytes (80 bits) into 16 5-bit chunks without padding.
	var bitBuf uint32
	var bits uint
	idx := 0
	for _, b := range raw {
		bitBuf = (bitBuf << 8) | uint32(b)
		bits += 8
		for bits >= 5 {
			bits -= 5
			syms[idx] = crockfordAlphabet[(bitBuf>>bits)&0x1F]
			idx++
		}
	}
	plain = fmt.Sprintf("RMX-%s-%s-%s-%s",
		string(syms[0:4]),
		string(syms[4:8]),
		string(syms[8:12]),
		string(syms[12:16]),
	)
	sum := sha256.Sum256([]byte(plain))
	hash = hex.EncodeToString(sum[:])
	hint = fmt.Sprintf("RMX-%s-...-%s", string(syms[0:4]), string(syms[12:16]))
	return plain, hash, hint, nil
}

// CanonicalizeAndHashRedeemCode normalizes user input into canonical RMX-XXXX-XXXX-XXXX-XXXX
// (accepting Crockford O->0 and I/L->1 aliases) and returns its SHA-256 hex digest.
func CanonicalizeAndHashRedeemCode(raw string) (canonical, hash string, ok bool) {
	s := strings.ToUpper(strings.TrimSpace(raw))
	s = strings.ReplaceAll(s, "-", "")
	s = strings.ReplaceAll(s, " ", "")
	if !strings.HasPrefix(s, "RMX") || len(s) != 19 {
		return "", "", false
	}
	body := s[3:]
	var buf [16]byte
	for i := 0; i < 16; i++ {
		ch := body[i]
		switch ch {
		case 'O':
			ch = '0'
		case 'I', 'L':
			ch = '1'
		}
		if !crockfordValid[ch] {
			return "", "", false
		}
		buf[i] = ch
	}
	canonical = fmt.Sprintf("RMX-%s-%s-%s-%s",
		string(buf[0:4]),
		string(buf[4:8]),
		string(buf[8:12]),
		string(buf[12:16]),
	)
	sum := sha256.Sum256([]byte(canonical))
	return canonical, hex.EncodeToString(sum[:]), true
}
