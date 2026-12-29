package repositories

import (
	"time"

	"deploycp/internal/models"
)

// nil IDs means unrestricted. An empty assignment must never become an
// unrestricted query. Do not load site users, environment or deployment data.
func (r *WebsiteRepository) DashboardSites(ids []uint) ([]models.Website, error) {
	var sites []models.Website
	q := r.db.Select("id", "name", "type", "enabled", "php_version", "app_runtime", "shell_runtime", "shell_runtime_version", "created_at", "updated_at")
	if ids != nil {
		if len(ids) == 0 {
			return nil, nil
		}
		q = q.Where("id IN ?", ids)
	}
	err := q.Preload("Domains").Order("id desc").Find(&sites).Error
	return sites, err
}

// A slow probe can finish after a newer one. Match the per-site history's
// ordering by observation time, with the ID breaking ties.
func (r *PlatformHealthRepository) RecentChecks(ids []uint, since, until time.Time) ([]models.PlatformHealthCheck, error) {
	var checks []models.PlatformHealthCheck
	ranked := r.db.Model(&models.PlatformHealthCheck{}).
		Select("website_id, status, service_status, http_status_code, checked_at, ROW_NUMBER() OVER (PARTITION BY website_id ORDER BY checked_at DESC, id DESC) AS sample_rank").
		Where("checked_at BETWEEN ? AND ?", since, until)
	if ids != nil {
		ranked = ranked.Where("website_id IN ?", ids)
	}
	err := r.db.Table("(?) AS recent", ranked).Where("sample_rank = 1").Find(&checks).Error
	return checks, err
}

func (r *SSLCertificateRepository) PlatformCertificates(ids []uint) ([]models.SSLCertificate, error) {
	var items []models.SSLCertificate
	q := r.db.Select("domain", "status", "cert_path", "key_path", "not_before", "not_after").Where("LOWER(TRIM(status)) = 'active'")
	if ids != nil {
		domains := r.db.Model(&models.WebsiteDomain{}).Select("LOWER(TRIM(domain))").Where("website_id IN ?", ids)
		q = q.Where("LOWER(TRIM(domain)) IN (?)", domains)
	}
	err := q.Order("id desc").Find(&items).Error
	return items, err
}

func (r *PlatformBackupRepository) LatestStatus() (models.PlatformBackup, error) {
	var backup models.PlatformBackup
	err := r.db.Select("website_id", "status", "created_at").Order("id desc").Limit(1).Find(&backup).Error
	return backup, err
}
