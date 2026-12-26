package webpolicy

import "regexp"

// The empty suffix serves htdocs itself. Only literal, non-hidden path
// components can appear in the unquoted Nginx root directive.
var publicPath = regexp.MustCompile(`^[a-zA-Z0-9_-][a-zA-Z0-9_.-]*(/[a-zA-Z0-9_-][a-zA-Z0-9_.-]*)*$`)

func ValidPublicSubpath(path string) bool {
	return path == "" || len(path) <= 255 && publicPath.MatchString(path)
}
