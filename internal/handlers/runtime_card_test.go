package handlers

import (
	"deploycp/internal/services"
	"testing"
)

func TestSystemRuntimeIsNotAnIndependentCopy(t *testing.T) {
	for _, kind := range []string{"node", "go", "python"} {
		v := kind + "22.4.1"
		def := services.RuntimeDefaultStatus{Runtime: kind, Version: v, Binary: "/usr/bin/" + kind}
		if currentRuntime(kind, v, def) {
			t.Fatal("blocked an independent copy", kind)
		}
		def.Managed = true
		if !currentRuntime(kind, v, def) {
			t.Fatal("missed a managed default", kind)
		}
	}
	if !currentRuntime("php", "8.5", services.RuntimeDefaultStatus{Runtime: "php", Version: "8.5.4"}) {
		t.Fatal("missing PHP series alias")
	}
}
