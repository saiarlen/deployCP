// Package linuxscripts supplies the same component catalog to the panel and installer.
package linuxscripts

import _ "embed"

//go:embed profiles.sh
var Profiles string

//go:embed ssh-protection.sh
var SSHProtection string

//go:embed docker-hosting.sh
var DockerHosting string
