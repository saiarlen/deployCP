package system

import (
	"context"
	"strings"
	"testing"
)

type recordingAudit struct{ payload string }

func (a *recordingAudit) RecordSystemAction(_ *uint, _ string, payload string, _ string) {
	a.payload = payload
}
func TestRunnerAuditsOutcomeWithoutCommandArguments(t *testing.T) {
	audit := &recordingAudit{}
	req := CommandRequest{Binary: "/bin/echo", Args: []string{"fixture-secret"}, Stdin: "private-input", AuditAction: "test"}
	result, err := NewRunner(audit).Run(context.Background(), req)
	if err != nil || !strings.Contains(result.Stdout, "fixture-secret") {
		t.Fatal("command failed")
	}
	if strings.Contains(audit.payload, "fixture-secret") || strings.Contains(audit.payload, "private-input") || !strings.Contains(audit.payload, "exit=0") {
		t.Fatal("unexpected audit contents")
	}
}
