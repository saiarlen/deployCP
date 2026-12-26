package hostops

import (
	"bytes"
	"encoding/json"
	"testing"
)

func TestClosedOperations(t *testing.T) {
	for _, r := range []Request{
		{Operation: "expand", Profile: "standard", Components: "php mariadb"},
		{Operation: "expand", Profile: "full", Components: "postgres redis ftp varnish"},
		{Operation: "expand", Profile: "full", Components: "php redis"},
		{Operation: "preview", Profile: "full"},
		{Operation: "logs", Unit: "php8.2-fpm", Lines: 200},
		{Operation: "restart", Unit: "redis-server"},
		{Operation: "status", Unit: "nginx"},
		{Operation: "adminer"}, {Operation: "adminer-stop"},
	} {
		data, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		got, err := decode(data)
		if got != r || err != nil {
			t.Fatalf("valid request rejected: %+v %v", r, err)
		}
	}
	for _, r := range []Request{
		{}, {Operation: "shell"}, {Operation: "adminer-stop", Unit: "nginx"}, {Operation: "adminer", Unit: "nginx"},
		{Operation: "preview", Profile: "custom"}, {Operation: "preview", Profile: "standard", Components: "php"},
		{Operation: "restart", Unit: "deploycp"}, {Operation: "start", Unit: "nginx.service"},
		{Operation: "stop", Unit: "other"}, {Operation: "logs", Unit: "cron", Lines: 1001},
		{Operation: "logs", Unit: "nginx", Lines: -1}, {Operation: "status", Unit: "nginx", Lines: 1},
		{Operation: "expand", Profile: "standard", Components: "php postgres"},
		{Operation: "expand", Profile: "full", Components: "redis postgres"},
		{Operation: "expand", Profile: "full", Components: "php php"},
		{Operation: "expand", Profile: "full", Components: "php  redis"},
		{Operation: "expand", Profile: "minimal", Components: "php"},
		{Operation: "expand", Profile: "standard", Components: "php", Unit: "nginx"},
	} {
		if err := r.validate(); err == nil {
			t.Fatalf("accepted unsupported request: %+v", r)
		}
	}
	for _, b := range [][]byte{nil, bytes.Repeat([]byte(" "), maxRequest+1), []byte("{"), []byte("{\"Operation\":\"adminer\",\"Path\":\"x\"}"), []byte("{\"Operation\":\"adminer\"}{}")} {
		if _, err := decode(b); err == nil {
			t.Fatal("accepted invalid request")
		}
	}
	if !execute(Request{Operation: "expand", Profile: "standard", Components: "php"}, nil).Failed {
		t.Fatal("allowed expansion without operation lock")
	}
}
func TestOutputBudget(t *testing.T) {
	var w limited
	payload := bytes.Repeat([]byte("a"), maxOutput+10)
	for i := 0; i < 2; i++ {
		n, err := w.Write(payload)
		if err != nil || n != len(payload) || w.buf.Len() != maxOutput {
			t.Fatal("incorrect output limit")
		}
	}
}
