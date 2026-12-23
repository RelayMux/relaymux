package auth

import (
	"encoding/hex"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"
	"golang.org/x/crypto/scrypt"

	"github.com/RelayMux/relaymux/internal/domain"
)

func makeTestScryptHash(t *testing.T, password, saltHexStr string) string {
	t.Helper()
	dk, err := scrypt.Key([]byte(password), []byte(saltHexStr), scryptN, scryptR, scryptP, scryptKeyBytes)
	if err != nil {
		t.Fatalf("scrypt.Key: %v", err)
	}
	return "scrypt$" + saltHexStr + "$" + hex.EncodeToString(dk)
}

func makeTestBcryptHash(t *testing.T, password, prefix string) string {
	t.Helper()
	raw, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	if err != nil {
		t.Fatalf("bcrypt.GenerateFromPassword: %v", err)
	}
	return prefix + string(raw[4:])
}

func TestVerifyPasswordLegacyFormatsAndMalformedInputs(t *testing.T) {
	const pass = "S3cur3-Legacy!Pass"
	pbkdf2Hash, err := HashPassword(pass)
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	bcrypt2a := makeTestBcryptHash(t, pass, "$2a$")
	bcrypt2b := makeTestBcryptHash(t, pass, "$2b$")
	bcrypt2y := makeTestBcryptHash(t, pass, "$2y$")
	const saltHex = "0123456789abcdef0123456789abcdef"
	scryptHash := makeTestScryptHash(t, pass, saltHex)

	// Prove salt is fed as raw UTF-8 string bytes, NOT hex-decoded bytes.
	decodedSalt, err := hex.DecodeString(saltHex)
	if err != nil {
		t.Fatal(err)
	}
	wrongSaltDK, err := scrypt.Key([]byte(pass), decodedSalt, scryptN, scryptR, scryptP, scryptKeyBytes)
	if err != nil {
		t.Fatal(err)
	}
	scryptWrongSaltHash := "scrypt$" + saltHex + "$" + hex.EncodeToString(wrongSaltDK)

	cases := []struct {
		name        string
		hash        string
		wantRehash  bool
		wantOK      bool
		wrongPassOK bool
	}{
		{name: "pbkdf2", hash: pbkdf2Hash, wantRehash: false, wantOK: true},
		{name: "bcrypt_2a", hash: bcrypt2a, wantRehash: true, wantOK: true},
		{name: "bcrypt_2b", hash: bcrypt2b, wantRehash: true, wantOK: true},
		{name: "bcrypt_2y", hash: bcrypt2y, wantRehash: true, wantOK: true},
		{name: "scrypt_utf8_salt", hash: scryptHash, wantRehash: true, wantOK: true},
		{name: "scrypt_decoded_salt_rejected", hash: scryptWrongSaltHash, wantRehash: true, wantOK: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := NeedsPasswordRehash(tc.hash); got != tc.wantRehash {
				t.Fatalf("NeedsPasswordRehash = %v, want %v", got, tc.wantRehash)
			}
			if got := VerifyPassword(pass, tc.hash); got != tc.wantOK {
				t.Fatalf("VerifyPassword(correct) = %v, want %v", got, tc.wantOK)
			}
			if VerifyPassword("wrong-password", tc.hash) {
				t.Fatal("VerifyPassword(wrong) unexpectedly returned true")
			}
		})
	}

	malformed := []string{
		"",
		"plain-text-password",
		"$2x$10$aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		"$2a$bad",
		"scrypt$onlytwo",
		"scrypt$$" + strings.Repeat("aa", 64),
		"scrypt$" + saltHex + "$not-valid-hex",
		"scrypt$" + saltHex + "$" + strings.Repeat("aa", 32),
		"scrypt$" + saltHex + "$aa$extra",
		"pbkdf2_sha256$100$salt$dk",
	}
	for _, bad := range malformed {
		if VerifyPassword(pass, bad) {
			t.Fatalf("VerifyPassword unexpectedly accepted malformed hash %q", bad)
		}
	}
}

func TestLoginLazyPasswordUpgradeBcryptAndScrypt(t *testing.T) {
	ctx := t.Context()
	st, svc := openAuthTestStore(t)

	cases := []struct {
		name     string
		email    string
		password string
		makeHash func(t *testing.T, password string) string
	}{
		{
			name:     "bcrypt_2a",
			email:    "legacy-2a@example.test",
			password: "LegacyBcrypt2a!Pass",
			makeHash: func(t *testing.T, pw string) string { return makeTestBcryptHash(t, pw, "$2a$") },
		},
		{
			name:     "bcrypt_2b",
			email:    "legacy-2b@example.test",
			password: "LegacyBcrypt2b!Pass",
			makeHash: func(t *testing.T, pw string) string { return makeTestBcryptHash(t, pw, "$2b$") },
		},
		{
			name:     "bcrypt_2y",
			email:    "legacy-2y@example.test",
			password: "LegacyBcrypt2y!Pass",
			makeHash: func(t *testing.T, pw string) string { return makeTestBcryptHash(t, pw, "$2y$") },
		},
		{
			name:     "scrypt",
			email:    "legacy-scrypt@example.test",
			password: "LegacyScrypt!Pass",
			makeHash: func(t *testing.T, pw string) string {
				return makeTestScryptHash(t, pw, "a1b2c3d4e5f60718293a4b5c6d7e8f90")
			},
		},
		{
			name:     "bcrypt_short_legacy_password",
			email:    "legacy-short@example.test",
			password: "12345",
			makeHash: func(t *testing.T, pw string) string { return makeTestBcryptHash(t, pw, "$2a$") },
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			legacyHash := tc.makeHash(t, tc.password)
			created, err := st.CreateUser(ctx, domain.User{
				Email:        tc.email,
				PasswordHash: legacyHash,
				Role:         domain.RoleUser,
				Status:       "active",
			})
			if err != nil {
				t.Fatalf("CreateUser: %v", err)
			}

			// Wrong password must fail and must NOT touch stored hash.
			if _, _, _, err := svc.Login(ctx, tc.email, "wrong-password", "192.0.2.1", "test"); !errors.Is(err, domain.ErrUnauthorized) {
				t.Fatalf("wrong password err = %v, want ErrUnauthorized", err)
			}
			unchanged, err := st.GetUserByID(ctx, created.ID)
			if err != nil {
				t.Fatal(err)
			}
			if unchanged.PasswordHash != legacyHash {
				t.Fatalf("hash mutated after failed login: got %q, want %q", unchanged.PasswordHash, legacyHash)
			}

			// Correct password must succeed and silently upgrade hash to pbkdf2_sha256$.
			loggedIn, _, _, err := svc.Login(ctx, tc.email, tc.password, "192.0.2.1", "test")
			if err != nil {
				t.Fatalf("Login with legacy hash failed: %v", err)
			}
			if !strings.HasPrefix(loggedIn.PasswordHash, pbkdf2Scheme+"$") {
				t.Fatalf("returned user hash not upgraded: %q", loggedIn.PasswordHash)
			}
			reloaded, err := st.GetUserByID(ctx, created.ID)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.HasPrefix(reloaded.PasswordHash, pbkdf2Scheme+"$") {
				t.Fatalf("stored hash not upgraded to pbkdf2_sha256$: %q", reloaded.PasswordHash)
			}
			if !VerifyPassword(tc.password, reloaded.PasswordHash) {
				t.Fatal("upgraded pbkdf2 hash failed verification")
			}

			// Second login must succeed without re-hashing again.
			if _, _, _, err := svc.Login(ctx, tc.email, tc.password, "192.0.2.1", "test"); err != nil {
				t.Fatalf("second login after upgrade failed: %v", err)
			}
			afterSecond, err := st.GetUserByID(ctx, created.ID)
			if err != nil {
				t.Fatal(err)
			}
			if afterSecond.PasswordHash != reloaded.PasswordHash {
				t.Fatal("pbkdf2 hash was unexpectedly rehashed on second login")
			}
		})
	}
}

func TestLoginLazyUpgradeGuardedByStatusAndTOTP(t *testing.T) {
	ctx := t.Context()
	st, svc := openAuthTestStore(t)
	now := time.Unix(1_800_000_000, 0)
	svc.SetClockForTest(func() time.Time { return now })

	// Disabled user must NOT upgrade hash.
	disabledHash := makeTestBcryptHash(t, "DisabledPass!1", "$2a$")
	disabled, err := st.CreateUser(ctx, domain.User{
		Email:        "disabled-legacy@example.test",
		PasswordHash: disabledHash,
		Role:         domain.RoleUser,
		Status:       "disabled",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := svc.Login(ctx, disabled.Email, "DisabledPass!1", "192.0.2.1", "test"); !errors.Is(err, domain.ErrAccountDisabled) {
		t.Fatalf("disabled login err = %v, want ErrAccountDisabled", err)
	}
	gotDisabled, err := st.GetUserByID(ctx, disabled.ID)
	if err != nil || gotDisabled.PasswordHash != disabledHash {
		t.Fatalf("disabled user hash mutated: %v %q", err, gotDisabled.PasswordHash)
	}

	// TOTP-enrolled user must NOT upgrade until valid TOTP is supplied.
	totpHash := makeTestScryptHash(t, "TotpLegacy!1", "deadbeefdeadbeefdeadbeefdeadbeef")
	totpUser, err := st.CreateUser(ctx, domain.User{
		Email:        "totp-legacy@example.test",
		PasswordHash: totpHash,
		Role:         domain.RoleUser,
		Status:       "active",
	})
	if err != nil {
		t.Fatal(err)
	}
	const secret = "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"
	if err := st.SetUserTOTP(ctx, domain.Actor{UserID: totpUser.ID}, totpUser.ID, secret, true, "test.totp"); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := svc.LoginWithTOTP(ctx, totpUser.Email, "TotpLegacy!1", "", "192.0.2.1", "test"); !errors.Is(err, domain.ErrTOTPRequired) {
		t.Fatalf("missing TOTP err = %v, want ErrTOTPRequired", err)
	}
	if _, _, _, err := svc.LoginWithTOTP(ctx, totpUser.Email, "TotpLegacy!1", "000000", "192.0.2.1", "test"); !errors.Is(err, domain.ErrInvalidTOTP) {
		t.Fatalf("invalid TOTP err = %v, want ErrInvalidTOTP", err)
	}
	gotBeforeTOTP, err := st.GetUserByID(ctx, totpUser.ID)
	if err != nil || gotBeforeTOTP.PasswordHash != totpHash {
		t.Fatalf("hash mutated before valid TOTP: %v %q", err, gotBeforeTOTP.PasswordHash)
	}
	code, err := GenerateTOTPCode(secret, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := svc.LoginWithTOTP(ctx, totpUser.Email, "TotpLegacy!1", code, "192.0.2.1", "test"); err != nil {
		t.Fatalf("valid TOTP login failed: %v", err)
	}
	gotAfterTOTP, err := st.GetUserByID(ctx, totpUser.ID)
	if err != nil || !strings.HasPrefix(gotAfterTOTP.PasswordHash, pbkdf2Scheme+"$") {
		t.Fatalf("hash not upgraded after valid TOTP: %v %q", err, gotAfterTOTP.PasswordHash)
	}
}

func TestLoginLazyUpgradeConcurrentRaceSafe(t *testing.T) {
	ctx := t.Context()
	st, svc := openAuthTestStore(t)
	const pass = "ConcurrentLegacy!9"
	legacyHash := makeTestBcryptHash(t, pass, "$2a$")
	u, err := st.CreateUser(ctx, domain.User{
		Email:        "race-legacy@example.test",
		PasswordHash: legacyHash,
		Role:         domain.RoleUser,
		Status:       "active",
	})
	if err != nil {
		t.Fatal(err)
	}

	const workers = 6
	start := make(chan struct{})
	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			<-start
			_, _, _, loginErr := svc.Login(ctx, u.Email, pass, "192.0.2.9", "race-test")
			errs <- loginErr
		})
	}
	close(start)
	wg.Wait()
	close(errs)

	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent login failed: %v", err)
		}
	}
	reloaded, err := st.GetUserByID(ctx, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(reloaded.PasswordHash, pbkdf2Scheme+"$") || !VerifyPassword(pass, reloaded.PasswordHash) {
		t.Fatalf("unexpected final hash after concurrent logins: %q", reloaded.PasswordHash)
	}
}
