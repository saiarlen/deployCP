package bootstrap

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"deploycp/internal/config"
	"deploycp/internal/models"
	"deploycp/internal/system"
	"gorm.io/gorm"
)

// Run as the controller. Serialize rotation with setup POSTs, including
// the final administrator check and invalidation of the old token.
func RotateSetupToken(cfg *config.Config, out io.Writer) error {
	if !cfg.App.Separated || os.Geteuid() == 0 {
		return errors.New("setup token rotation requires the controller")
	}
	lock, e := system.LockExistingOperations(cfg.Database.SQLitePath)
	if e != nil {
		return e
	}
	defer lock.Close()
	return readInventory(cfg, func(db *gorm.DB) error {
		var n int64
		if e := db.Unscoped().Model(&models.User{}).Where("is_admin = ? OR role = ?", true, "admin").Count(&n).Error; e != nil {
			return e
		}
		if n != 0 {
			return errors.New("setup is complete. Use your administrator login")
		}
		dir := filepath.Dir(cfg.Database.SQLitePath)
		f, e := os.CreateTemp(dir, ".setup-")
		if e != nil {
			return e
		}
		defer os.Remove(f.Name())
		var random [24]byte
		rand.Read(random[:])
		token := fmt.Sprintf("%x", random)
		_, e = fmt.Fprintln(f, token)
		closeErr := f.Close()
		if e != nil {
			return e
		}
		if closeErr != nil {
			return closeErr
		}
		if e = os.Rename(f.Name(), filepath.Join(dir, "setup-token")); e != nil {
			return e
		}
		_, e = fmt.Fprintln(out, token)
		return e
	})
}
