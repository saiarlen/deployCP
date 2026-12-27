package containers

import (
	"errors"
	"fmt"
	"strings"
)

// Panel values stay literal. Only Compose environment values can reference
// shared variables. A reference never grants a service the entire variable set.
func panelEnv(o Options, services map[string]*Service) (map[string]string, map[string]map[string]string, error) {
	vars := map[string]string{}
	scoped := map[string]map[string]string{}
	for _, block := range []struct {
		body   string
		shared bool
	}{{o.Vars, true}, {o.Env, false}} {
		for _, line := range strings.Split(strings.ReplaceAll(block.body, "\r\n", "\n"), "\n") {
			if strings.TrimSpace(line) == "" {
				continue
			}
			key, value, ok := strings.Cut(line, "=")
			if !ok || strings.ContainsAny(value, "\r\x00") {
				return nil, nil, errors.New("use one KEY=value per line")
			}
			dst := vars
			if !block.shared {
				name := o.Primary
				if prefix, k, has := strings.Cut(key, "."); has {
					name, key = prefix, k
				}
				if services[name] == nil {
					return nil, nil, errors.New("check each service prefix against the selected project")
				}
				if scoped[name] == nil {
					scoped[name] = map[string]string{}
				}
				dst = scoped[name]
			}
			if !envKey.MatchString(key) {
				return nil, nil, errors.New("invalid environment variable name")
			}
			if _, exists := dst[key]; exists {
				return nil, nil, fmt.Errorf("duplicate variable %s in the same scope", key)
			}
			dst[key] = value
		}
	}
	return vars, scoped, nil
}

func variableNames(text string) []string {
	var names []string
	for _, line := range strings.Split(text, "\n") {
		if name, _, ok := strings.Cut(line, "="); ok {
			names = append(names, name)
		}
	}
	return names
}

func (s *Summary) publicOptions(o Options) {
	s.EnvKeys = variableNames(o.Env)
	s.VarKeys = variableNames(o.Vars)
	o.Env, o.Vars, o.ClearEnv = "", "", false
	s.Options = o
}
