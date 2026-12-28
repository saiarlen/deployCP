package services

import (
	"testing"

	"deploycp/internal/containers"
	"deploycp/internal/hostops"
	"deploycp/internal/models"
)

func TestForwardChoices(t *testing.T) {
	other := uint(42)
	site := &models.Website{ID: 2, Name: "studio", Type: "docker", Enabled: true, Domains: []models.WebsiteDomain{{Primary: true, Domain: "studio.test"}}}
	dbs := []models.DatabaseConnection{
		{ID: 1, Label: "studio", Engine: "postgres", Database: "studio", Host: "127.0.0.1", Port: 5432},
		{ID: 2, WebsiteID: &other, Engine: "postgres", Database: "other", Host: "localhost", Port: 5432},
		{ID: 3, WebsiteID: &site.ID, Engine: "postgres", Database: "studio", Host: "remote.test", Port: 5432},
		{ID: 4, WebsiteID: &site.ID, Engine: "mariadb", Database: "studio", Host: "127.0.0.1", Port: 3306},
		{ID: 5, WebsiteID: &site.ID, Engine: "mariadb", Database: "another", Host: "127.0.0.1", Port: 3306},
	}
	caches := []models.RedisConnection{
		{ID: 1, WebsiteID: &site.ID, Host: "localhost", Port: 6381},
		{ID: 2, WebsiteID: &other, Host: "localhost", Port: 6382},
		{ID: 3, WebsiteID: &site.ID, Host: "remote.test", Port: 6383},
	}
	relay := hostops.RelayRecord{Relay: containers.Relay{ID: site.ID, Service: "db", Target: 3306, Local: true, Port: 13306}, Domain: "studio.test", Enabled: true, Revision: "new"}
	relay.Status = "Active"
	relays := []hostops.RelayRecord{relay}
	for i := range 6 {
		bad := relay
		bad.Port += i + 1
		switch i {
		case 0:
			bad.ID++
		case 1:
			bad.Enabled = false
		case 2:
			bad.Pending = true
		case 3:
			bad.Local = false
		case 4:
			bad.Domain = "other.test"
		case 5:
			bad.Status = "Suspended"
		}
		relays = append(relays, bad)
	}
	current := []hostops.ForwardTarget{{Kind: "redis", Resource: 1, Port: 6381}}
	choices := forwardChoices(site, dbs, caches, relays, current)
	if len(choices) != 3 || choices[0].Port != 13306 || choices[1].Port != 3306 || choices[2].Port != 6381 || !choices[2].Selected || choices[0].Selected {
		t.Fatal(choices)
	}
	// Repository returns most recent first. A new database on the same
	// listener must not hide or silently switch an existing permission.
	sql := choices[1]
	fresh := forwardChoices(site, []models.DatabaseConnection{dbs[4], dbs[3]}, nil, nil, []hostops.ForwardTarget{sql.target})
	if len(fresh) != 1 || !fresh[0].Selected || fresh[0].Key != sql.Key {
		t.Fatal("lost selected SQL listener", fresh)
	}
	for _, keys := range [][]string{nil, {"127.0.0.1:22"}, {"relay:13306:0::old"}, {choices[0].Key, choices[0].Key}, {choices[0].Key, "other"}} {
		if _, e := selectedTargets(choices, keys); e == nil {
			t.Fatal("accepted invalid destinations", keys)
		}
	}
	if got, e := selectedTargets(choices, []string{choices[2].Key, choices[0].Key}); e != nil || len(got) != 2 || got[0].Revision != "new" {
		t.Fatal(got, e)
	}
	site.Enabled = false
	if len(forwardChoices(site, dbs, caches, relays, current)) != 0 {
		t.Fatal("disabled site")
	}
	site.Enabled = true
	site.Type = "proxy"
	site.AppRuntime = "node"
	site.Host = "127.0.0.1"
	site.Port = 3010
	if got := forwardChoices(site, nil, nil, relays, nil); len(got) != 1 || got[0].Port != 3010 {
		t.Fatal(got)
	}
}
