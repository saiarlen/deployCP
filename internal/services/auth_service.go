package services

import (
	"crypto/subtle"
	"errors"
	"fmt"
	"net/mail"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"gorm.io/gorm"

	"deploycp/internal/config"
	"deploycp/internal/models"
	"deploycp/internal/repositories"
	"deploycp/internal/utils"
)

type AuthService struct {
	cfg      *config.Config
	users    *repositories.UserRepository
	sessions *repositories.SessionRepository
	audit    *AuditService
}

func NewAuthService(cfg *config.Config, users *repositories.UserRepository, sessions *repositories.SessionRepository, audit *AuditService) *AuthService {
	return &AuthService{cfg: cfg, users: users, sessions: sessions, audit: audit}
}

func (s *AuthService) EnsureBootstrapAdmin() error {
	_, err := s.users.FirstAdmin()
	if err == nil {
		return nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	// If no credentials in .env, skip — the setup page will handle it.
	if strings.TrimSpace(s.cfg.Security.BootstrapAdminUser) == "" || strings.TrimSpace(s.cfg.Security.BootstrapAdminPass) == "" {
		return nil
	}
	hash, err := utils.HashPassword(s.cfg.Security.BootstrapAdminPass)
	if err != nil {
		return err
	}
	email := strings.TrimSpace(s.cfg.Security.BootstrapAdminEmail)
	if email == "" {
		email = "admin@localhost"
	}
	admin := &models.User{
		Username:     s.cfg.Security.BootstrapAdminUser,
		Email:        email,
		PasswordHash: hash,
		Role:         "admin",
		IsAdmin:      true,
		IsActive:     true,
	}
	return s.users.CreateFirstAdmin(admin)
}

func (s *AuthService) NeedsSetup() bool {
	_, err := s.users.FirstAdmin()
	return errors.Is(err, gorm.ErrRecordNotFound)
}

func (s *AuthService) CreateInitialAdmin(name, email, username, password, token string) error {
	tokenPath := filepath.Join(s.cfg.Paths.StorageRoot, "setup-token")
	if s.cfg.App.Separated {
		tokenPath = filepath.Join(filepath.Dir(s.cfg.Database.SQLitePath), "setup-token")
	}
	if s.cfg.Security.SetupTokenRequired {
		info, err := os.Lstat(tokenPath)
		if err != nil || !info.Mode().IsRegular() || info.Size() > 512 || time.Since(info.ModTime()) >= time.Hour || info.ModTime().After(time.Now().Add(time.Minute)) {
			return errors.New("Your setup token has expired or is unavailable. Run sudo deploycp setup-token on the server.")
		}
		data, err := os.ReadFile(tokenPath)
		key := strings.TrimSpace(string(data))
		if err != nil || len(key) < 32 || subtle.ConstantTimeCompare([]byte(strings.TrimSpace(token)), []byte(key)) != 1 {
			return errors.New("Invalid setup token. Check the token file on your server.")
		}
	}
	if !s.NeedsSetup() {
		return fmt.Errorf("admin already exists")
	}
	name = strings.TrimSpace(name)
	email = strings.ToLower(strings.TrimSpace(email))
	username = strings.ToLower(strings.TrimSpace(username))
	if name == "" || email == "" || username == "" || password == "" {
		return fmt.Errorf("all fields are required")
	}
	if len(username) < 3 {
		return fmt.Errorf("username must be at least 3 characters")
	}
	if len(password) < 10 {
		return fmt.Errorf("password must be at least 10 characters")
	}
	if _, err := mail.ParseAddress(email); err != nil {
		return fmt.Errorf("valid email is required")
	}
	hash, err := utils.HashPassword(password)
	if err != nil {
		return err
	}
	admin := &models.User{
		Username:     username,
		Name:         name,
		Email:        email,
		PasswordHash: hash,
		Role:         "admin",
		IsAdmin:      true,
		IsActive:     true,
	}
	if err := s.users.CreateFirstAdmin(admin); err != nil {
		return err
	}
	if s.cfg.Security.SetupTokenRequired {
		_ = os.Remove(tokenPath)
	}
	s.audit.Record(&admin.ID, "auth.setup.complete", "user", "self", "", nil)
	return nil
}

func (s *AuthService) Authenticate(username, password, code string) (*models.User, error) {
	identifier := strings.TrimSpace(username)
	if identifier == "" || password == "" {
		return nil, errors.New("invalid username or password")
	}
	var (
		u   *models.User
		err error
	)
	if strings.Contains(identifier, "@") {
		u, err = s.users.FindByEmail(strings.ToLower(identifier))
	} else {
		u, err = s.users.FindByUsername(strings.ToLower(identifier))
	}
	if err != nil {
		return nil, errors.New("invalid username or password")
	}
	if !u.IsActive || !utils.VerifyPassword(u.PasswordHash, password) {
		return nil, errors.New("invalid username or password")
	}
	factor, err := s.users.Factor(u.ID)
	if err != nil {
		return nil, errors.New("Sign-in verification is temporarily unavailable.")
	}
	if factor != nil {
		if strings.TrimSpace(code) == "" {
			return nil, s.newLoginChallenge(u, factor)
		}
		if err := s.verifyFactor(factor, code); err != nil {
			return nil, err
		}
	}
	_ = s.users.UpdateLastLogin(u.ID)
	return u, nil
}

func (s *AuthService) RecordLogin(uid *uint, ip string) {
	action := "auth.login.failed"
	if uid != nil {
		action = "auth.login.success"
	}
	s.audit.Record(uid, action, "user", "self", ip, nil)
}

func (s *AuthService) ActiveSessions(uid uint) ([]models.AuthSession, error) {
	return s.sessions.ListActive(uid)
}
func (s *AuthService) RevokeSessions(uid uint, current string, target uint, ip string) error {
	if current == "" {
		return errors.New("current login is unavailable")
	}
	if err := s.sessions.RevokeOthers(uid, current, target); err != nil {
		return err
	}
	s.audit.Record(&uid, "auth.session.revoke", "session", fmt.Sprint(target), ip, map[string]bool{"all_others": target == 0})
	return nil
}

func (s *AuthService) ChangePassword(userID uint, current, next string) error {
	if !utf8.ValidString(next) || utf8.RuneCountInString(next) < 10 || strings.TrimSpace(next) == "" {
		return errors.New("use at least 10 characters for your new password")
	}
	if len(next) > 72 {
		return errors.New("new password exceeds 72 bytes. Use a shorter password")
	}
	u, err := s.users.FindByID(userID)
	if err != nil {
		return err
	}
	if !utils.VerifyPassword(u.PasswordHash, current) {
		return errors.New("current password is incorrect")
	}
	hash, err := utils.HashPassword(next)
	if err != nil {
		return err
	}
	if err := s.users.UpdatePassword(userID, u.PasswordHash, hash); err != nil {
		return err
	}
	s.audit.Record(&userID, "auth.password.update", "user", "self", "", nil)
	return nil
}

func (s *AuthService) UpdateProfile(userID uint, name, email string) error {
	u, err := s.users.FindByID(userID)
	if err != nil {
		return err
	}
	nextName := strings.TrimSpace(name)
	nextEmail := strings.ToLower(strings.TrimSpace(email))
	if nextName == "" {
		return fmt.Errorf("name is required")
	}
	if !utf8.ValidString(nextName) || !utf8.ValidString(nextEmail) || strings.ContainsAny(nextName, "\x00\r\n") {
		return errors.New("Enter a valid name and email address.")
	}
	if utf8.RuneCountInString(nextName) > 150 || utf8.RuneCountInString(nextEmail) > 150 {
		return errors.New("name and email must each be 150 characters or fewer")
	}
	// Allow existing local bootstrap addresses when changing only the name.
	_, domain, _ := strings.Cut(nextEmail, "@")
	changed := !strings.EqualFold(nextEmail, strings.TrimSpace(u.Email))
	if address, err := mail.ParseAddress(nextEmail); err != nil || address.Address != nextEmail || (changed && !strings.Contains(domain, ".")) {
		return fmt.Errorf("valid email is required")
	}
	if existing, err := s.users.FindByEmail(nextEmail); err == nil && existing.ID != userID {
		return errors.New("Another account uses this email address. Enter a different email address.")
	} else if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	u.Name = nextName
	u.Email = nextEmail
	if err := s.users.UpdateProfile(u); err != nil {
		return err
	}
	s.audit.Record(&userID, "auth.profile.update", "user", "self", "", map[string]any{
		"name":  nextName,
		"email": nextEmail,
	})
	return nil
}

func (s *AuthService) ConfirmIdentity(uid uint, password, code, ip string) bool {
	user, err := s.users.FindByID(uid)
	valid := err == nil && user.IsActive && utils.VerifyPassword(user.PasswordHash, password)
	if valid {
		factor, err := s.users.Factor(uid)
		valid = err == nil && (factor == nil || s.verifyFactor(factor, code) == nil)
	}
	s.audit.Record(&uid, "auth.database.confirm", "user", "self", ip, map[string]bool{"verified": valid})
	return valid
}
