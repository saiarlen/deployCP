package services

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/pquerna/otp"
	"github.com/pquerna/otp/totp"

	"deploycp/internal/feedback"
	"deploycp/internal/models"
	"deploycp/internal/utils"
)

var errVerification = errors.New("Verification required. Enter a fresh authenticator code or an unused recovery code.")

// LoginChallenge is an incomplete login, never an authenticated user. Only
// its random ID travels in the form. The record stays in server-side storage.
type LoginChallenge struct {
	ID       string
	UID      uint
	Expires  int64
	Proof    string
	Attempts int
}

func (*LoginChallenge) Error() string { return errVerification.Error() }

func (s *AuthService) newLoginChallenge(u *models.User, f *models.TwoFactor) *LoginChallenge {
	p := &LoginChallenge{ID: rand.Text(), UID: u.ID, Expires: time.Now().Add(5 * time.Minute).Unix()}
	p.Proof = s.loginProof(p, u, f)
	return p
}

// Password changes, a replaced factor, a previously consumed code and
// session key rotation all invalidate an outstanding challenge.
func (s *AuthService) loginProof(p *LoginChallenge, u *models.User, f *models.TwoFactor) string {
	mac := hmac.New(sha256.New, []byte(s.cfg.Security.SessionSecret))
	fmt.Fprintf(mac, "deploycp/login/%s/%d/%d/%s/%s/%d/%s", p.ID, u.ID, p.Expires, u.PasswordHash, f.EncryptedSecret, f.LastCounter, f.RecoveryHashes)
	return fmt.Sprintf("%x", mac.Sum(nil))
}

var ErrLoginExpired = errors.New("Verification expired. Sign in again.")

func (p *LoginChallenge) Valid() bool {
	return p != nil && p.UID != 0 && p.ID != "" && p.Expires > time.Now().Unix() && p.Attempts < 5
}

func (s *AuthService) VerifyLogin(p *LoginChallenge, code string) (*models.User, error) {
	if !p.Valid() {
		return nil, ErrLoginExpired
	}
	u, err := s.users.FindByID(p.UID)
	if err != nil || !u.IsActive {
		return nil, ErrLoginExpired
	}
	f, err := s.users.Factor(u.ID)
	if err != nil || f == nil || !hmac.Equal([]byte(p.Proof), []byte(s.loginProof(p, u, f))) {
		return nil, ErrLoginExpired
	}
	if err := s.verifyFactor(f, code); err != nil {
		return nil, err
	}
	_ = s.users.UpdateLastLogin(u.ID)
	return u, nil
}

type pendingFactor struct {
	UID      uint
	Session  string
	Secret   string
	Deadline int64
}

func (s *AuthService) FactorEnabled(uid uint) (bool, error) {
	f, err := s.users.Factor(uid)
	return f != nil, err
}

func (s *AuthService) BeginFactor(uid uint, current, password string) (*otp.Key, string, error) {
	user, err := s.users.FindByID(uid)
	if err != nil || current == "" || !utils.VerifyPassword(user.PasswordHash, password) {
		return nil, "", errors.New("Check your current password and try again.")
	}
	if on, err := s.FactorEnabled(uid); err != nil || on {
		return nil, "", errors.New("Cannot start enrollment. Refresh your profile.")
	}
	key, err := totp.Generate(totp.GenerateOpts{Issuer: "DeployCP", AccountName: user.Username})
	if err != nil {
		return nil, "", err
	}
	payload, err := json.Marshal(pendingFactor{uid, current, key.Secret(), time.Now().Add(10 * time.Minute).Unix()})
	if err != nil {
		return nil, "", err
	}
	ticket, err := utils.EncryptString("factor-enrollment/"+s.cfg.Security.SessionSecret, string(payload))
	return key, ticket, err
}

func matchingCounter(secret, code string, now time.Time) int64 {
	if len(code) != 6 {
		return 0
	}
	for _, offset := range []int64{0, -1, 1} {
		counter := now.Unix()/30 + offset
		ok, err := totp.ValidateCustom(code, secret, time.Unix(counter*30, 0), totp.ValidateOpts{Period: 30, Digits: otp.DigitsSix, Algorithm: otp.AlgorithmSHA1})
		if err == nil && ok {
			return counter
		}
	}
	return 0
}

func recoveryHash(code string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(code))) }

func (s *AuthService) ConfirmFactor(uid uint, current, ticket, code, ip string) ([]string, error) {
	raw, err := utils.DecryptString("factor-enrollment/"+s.cfg.Security.SessionSecret, ticket)
	var enrollment pendingFactor
	now := time.Now()
	if err != nil || json.Unmarshal([]byte(raw), &enrollment) != nil || enrollment.UID != uid || enrollment.Session != current || enrollment.Deadline <= now.Unix() {
		return nil, feedback.Failure("ENROLLMENT_EXPIRED", "Enrollment expired.", "Start again from your profile.")
	}
	counter := matchingCounter(enrollment.Secret, strings.TrimSpace(code), now)
	if counter == 0 {
		return nil, errors.New("Invalid authenticator code. Start enrollment again.")
	}
	encrypted, err := utils.EncryptString("factor/"+s.cfg.Security.StorageKey(), enrollment.Secret)
	if err != nil {
		return nil, err
	}
	codes := make([]string, 8)
	hashes := make([]string, len(codes))
	for i := range codes {
		var value [16]byte
		if _, err := rand.Read(value[:]); err != nil {
			return nil, err
		}
		codes[i] = base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(value[:])
		hashes[i] = recoveryHash(codes[i])
	}
	factor := &models.TwoFactor{UserID: uid, EncryptedSecret: encrypted, LastCounter: counter, RecoveryHashes: strings.Join(hashes, ",")}
	if err := s.users.SetFactor(factor, current, true); err != nil {
		return nil, feedback.Failure("ENROLLMENT_FAILED", "Could not activate two-factor authentication.", "Check your profile.")
	}
	s.audit.Record(&uid, "auth.factor.enabled", "user", "self", ip, nil)
	return codes, nil
}

func (s *AuthService) verifyFactor(f *models.TwoFactor, code string) error {
	code = strings.ToUpper(strings.TrimSpace(code))
	if len(code) == 26 {
		hashes := strings.Split(f.RecoveryHashes, ",")
		hash := recoveryHash(code)
		for i, h := range hashes {
			if h == hash {
				updated := strings.Join(append(hashes[:i], hashes[i+1:]...), ",")
				if s.users.ConsumeFactor(f, f.LastCounter, updated) == nil {
					s.audit.Record(&f.UserID, "auth.recovery.used", "user", "self", "", map[string]int{"remaining": len(hashes) - 1})
					return nil
				}
			}
		}
		return errVerification
	}
	secret, err := utils.DecryptString("factor/"+s.cfg.Security.StorageKey(), f.EncryptedSecret)
	if err != nil {
		return errVerification
	}
	counter := matchingCounter(secret, code, time.Now())
	if counter <= f.LastCounter || s.users.ConsumeFactor(f, counter, f.RecoveryHashes) != nil {
		return errVerification
	}
	return nil
}

func (s *AuthService) DisableFactor(uid uint, current, password, code, ip string) error {
	user, err := s.users.FindByID(uid)
	if err != nil || !utils.VerifyPassword(user.PasswordHash, password) {
		return errors.New("Check your current password and try again.")
	}
	f, err := s.users.Factor(uid)
	if err != nil || f == nil || s.verifyFactor(f, code) != nil {
		return errVerification
	}
	if err := s.users.SetFactor(f, current, false); err != nil {
		return feedback.Failure("FACTOR_DISABLE", "Could not disable two-factor authentication.", "Try again.")
	}
	s.audit.Record(&uid, "auth.factor.disabled", "user", "self", ip, nil)
	return nil
}
