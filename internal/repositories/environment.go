package repositories

import (
	"errors"
	"fmt"

	"deploycp/internal/models"
	"deploycp/internal/utils"
	"gorm.io/gorm"
)

// Bind protected values to the platform and variable name. Copying a stored
// value to a different platform or key must never change that application's
// environment silently.
func (r *GoAppRepository) environmentSecret(id uint, key string) string {
	return fmt.Sprintf("deploycp/env/v1/%d/%d/%s/%s", id, len(key), key, r.secret)
}

func (r *GoAppRepository) replaceEnvironment(tx *gorm.DB, id uint, env map[string]string) error {
	if r.secret == "" || id == 0 {
		return errors.New("missing environment encryption settings")
	}
	if err := tx.Where("go_app_id = ?", id).Delete(&models.AppEnvVar{}).Error; err != nil {
		return err
	}
	for k, v := range env {
		protected, err := utils.EncryptString(r.environmentSecret(id, k), v)
		if err != nil {
			return err
		}
		if err = tx.Create(&models.AppEnvVar{GoAppID: id, Key: k, Value: protected}).Error; err != nil {
			return err
		}
	}
	return nil
}

func (r *GoAppRepository) openEnvironment(app *models.GoApp) error {
	for i := range app.EnvVars {
		row := &app.EnvVars[i]
		value, err := utils.DecryptString(r.environmentSecret(app.ID, row.Key), row.Value)
		if err != nil || r.secret == "" {
			return fmt.Errorf("unable to read environment for platform %d", app.ID)
		}
		row.Value = value
	}
	return nil
}
