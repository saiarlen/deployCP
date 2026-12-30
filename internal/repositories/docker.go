package repositories

import (
	"time"

	"deploycp/internal/models"
	"gorm.io/gorm"
)

func (r *WebsiteRepository) DockerHistory(id uint, since time.Time) ([]models.DockerMetric, error) {
	if id == 0 {
		return r.LatestDocker(nil, since, time.Now())
	}
	var data []models.DockerMetric
	err := r.db.Where("at >= ? AND website_id=?", since, id).Order("at desc, id desc").Limit(1440).Find(&data).Error
	return data, err
}
func (r *WebsiteRepository) LatestDocker(ids []uint, since, until time.Time) ([]models.DockerMetric, error) {
	var data []models.DockerMetric
	ranked := r.db.Model(&models.DockerMetric{}).
		Select("id, ROW_NUMBER() OVER (PARTITION BY website_id ORDER BY at DESC, id DESC) AS sample_rank").
		Where("at BETWEEN ? AND ?", since, until)
	if ids != nil {
		ranked = ranked.Where("website_id IN ?", ids)
	}
	latest := r.db.Table("(?) AS recent", ranked).Select("id").Where("sample_rank = 1")
	err := r.db.Where("id IN (?)", latest).Find(&data).Error
	return data, err
}
func (r *WebsiteRepository) DockerSites() ([]models.Website, error) {
	var sites []models.Website
	err := r.db.Preload("SiteUser").Preload("Domains").Where("type = ?", "docker").Find(&sites).Error
	return sites, err
}
func (r *WebsiteRepository) RecordDocker(data *models.DockerMetric) error {
	// A sample may have started just before deletion.
	return r.db.Transaction(func(tx *gorm.DB) error {
		var count int64
		if err := tx.Model(&models.Website{}).Where("id = ?", data.WebsiteID).Count(&count).Error; err != nil {
			return err
		}
		if count == 0 {
			return gorm.ErrRecordNotFound
		}
		return tx.Create(data).Error
	})
}
func (r *WebsiteRepository) CleanDocker(before time.Time) error {
	return r.db.Where("at < ?", before).Delete(&models.DockerMetric{}).Error
}
