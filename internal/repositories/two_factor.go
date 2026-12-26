package repositories

import (
	"fmt"

	"deploycp/internal/models"

	"gorm.io/gorm"
)

func (r *UserRepository) Factor(uid uint) (*models.TwoFactor, error) {
	var factor models.TwoFactor
	result := r.db.Where("user_id = ?", uid).Limit(1).Find(&factor)
	if result.Error != nil || result.RowsAffected == 0 {
		return nil, result.Error
	}
	return &factor, nil
}

// A successful code may only be used once, including overlapping login requests.
func (r *UserRepository) ConsumeFactor(f *models.TwoFactor, counter int64, hashes string) error {
	res := r.db.Model(&models.TwoFactor{}).
		Where("user_id=? AND last_counter=? AND recovery_hashes=? AND encrypted_secret=?", f.UserID, f.LastCounter, f.RecoveryHashes, f.EncryptedSecret).
		Updates(map[string]any{"last_counter": counter, "recovery_hashes": hashes})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected != 1 {
		return fmt.Errorf("verification code already consumed")
	}
	return nil
}

func (r *UserRepository) SetFactor(f *models.TwoFactor, current string, enable bool) error {
	if current == "" {
		return fmt.Errorf("sign in again")
	}
	return r.db.Transaction(func(tx *gorm.DB) error {
		if enable {
			if err := tx.Create(f).Error; err != nil {
				return err
			}
		} else {
			res := tx.Where("user_id=? AND encrypted_secret=?", f.UserID, f.EncryptedSecret).Delete(&models.TwoFactor{})
			if res.Error != nil {
				return res.Error
			}
			if res.RowsAffected != 1 {
				return fmt.Errorf("account settings changed, refresh the page")
			}
		}
		return (&SessionRepository{tx}).RevokeOthers(f.UserID, current, 0)
	})
}

func (r *UserRepository) ActiveFactorCount() (int64, error) {
	var count int64
	err := r.db.Model(&models.TwoFactor{}).Where("user_id IN (?)", r.db.Model(&models.User{}).Select("id").Where("is_active=?", true)).Count(&count).Error
	return count, err
}
