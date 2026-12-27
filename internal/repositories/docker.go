package repositories

import (
	"deploycp/internal/models"
	"time"
)

func (r *WebsiteRepository) DockerHistory(id uint, since time.Time) ([]models.DockerMetric, error) {
	var data []models.DockerMetric
	q := r.db.Where("at >= ?", since)
	if id != 0 {
		q = q.Where("website_id=?", id).Order("id desc").Limit(1440)
	} else {
		q = r.db.Where("id IN (?)", q.Model(&models.DockerMetric{}).Select("MAX(id)").Group("website_id"))
	}
	return data, q.Find(&data).Error
}
func (r *WebsiteRepository) DockerSites() ([]models.Website, error) {
	var sites []models.Website
	err := r.db.Preload("SiteUser").Preload("Domains").Where("type = ?", "docker").Find(&sites).Error
	return sites, err
}
func (r *WebsiteRepository) RecordDocker(data *models.DockerMetric) error {
	return r.db.Create(data).Error
}
func (r *WebsiteRepository) CleanDocker(before time.Time) error {
	return r.db.Where("at < ?", before).Delete(&models.DockerMetric{}).Error
}
