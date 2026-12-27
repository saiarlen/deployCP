package models

import "time"

// Counters only. Docker config, command output and environment never belong here.
type DockerMetric struct {
	ID                       uint      `json:"-"`
	WebsiteID                uint      `gorm:"index:idx_container_time,priority:1"`
	At                       time.Time `gorm:"index:idx_container_time,priority:2;index"`
	Status                   string
	CPU, Memory              float64
	Running, Total, Restarts int
	Available                bool
}
