package validators

import (
	"strings"
	"testing"

	"deploycp/internal/feedback"
)

func TestValidationFeedback(t *testing.T) {
	for field, err := range map[string]error{
		"application_domain": ValidateDomains([]string{"https://private.example/path"}),
		"php_version":        ValidatePHPVersion("private"),
	} {
		n := feedback.Public(err)
		if n.Code != "CHECK_INPUT" || n.Fields[field] != n.Title || strings.Contains(n.Title, "private") {
			t.Fatal(field, n)
		}
	}
	if ValidatePHPVersion("8.5") != nil || ValidateDomains([]string{"app.example"}) != nil {
		t.Fatal("valid platform rejected")
	}
}
