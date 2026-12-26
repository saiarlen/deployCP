package services

import (
	"encoding/json"
	"fmt"
)

const DatabaseAccessKey = "panel_database_access"

type DatabaseAccess struct {
	MariaDB   string `json:"mariadb"`
	Postgres  string `json:"postgres"`
	Redis     string `json:"redis"`
	Reconfirm bool   `json:"reconfirm"`
	AutoLogin bool   `json:"auto_login"`
}

func InitialDatabaseAccess() DatabaseAccess {
	return DatabaseAccess{MariaDB: "admin", Postgres: "admin", Redis: "admin"}
}

func (p DatabaseAccess) Validate() error {
	for _, mode := range []string{p.MariaDB, p.Postgres, p.Redis} {
		switch mode {
		case "platform", "admin", "disabled":
		default:
			return fmt.Errorf("choose an access level for each database tool")
		}
	}
	return nil
}

// Platform ownership and authenticated role checks still run independently.
func (p DatabaseAccess) Allows(tool, role string) bool {
	var mode string
	switch tool {
	case "mariadb":
		mode = p.MariaDB
	case "postgres":
		mode = p.Postgres
	case "redis":
		mode = p.Redis
	}
	if role == "admin" {
		return mode == "platform" || mode == "admin"
	}
	return mode == "platform" && (role == "site_manager" || role == "user")
}

func (s *SettingsService) DatabaseAccess() (DatabaseAccess, error) {
	raw, err := s.repo.Get(DatabaseAccessKey)
	var p DatabaseAccess
	if err != nil || json.Unmarshal([]byte(raw), &p) != nil || p.Validate() != nil {
		return DatabaseAccess{}, fmt.Errorf("could not load database tool permissions")
	}
	return p, nil
}

func (s *SettingsService) SaveDatabaseAccess(p DatabaseAccess, actor *uint, ip string) error {
	if err := p.Validate(); err != nil {
		return err
	}
	value, err := json.Marshal(p)
	if err != nil {
		return err
	}
	if err := s.repo.Set(DatabaseAccessKey, string(value), false); err != nil {
		return err
	}
	s.audit.Record(actor, "database.access.update", "setting", DatabaseAccessKey, ip, p)
	return nil
}

func (s *SettingsService) AuditDatabaseTool(tool, id string, allowed bool, actor *uint, ip string) {
	action := "database.tool.open"
	if !allowed {
		action = "database.tool.denied"
	}
	s.audit.Record(actor, action, tool, id, ip, nil)
}
