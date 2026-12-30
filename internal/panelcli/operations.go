// Package panelcli hands installed platform and inspection commands to the
// controller identity before opening SQLite or reading platform configuration.
package panelcli

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"

	"deploycp/internal/panelidentity"
	"deploycp/internal/panellistener"
	"github.com/joho/godotenv"
)

const installed = "/opt/deploycp/bin/deploycp"
const Worker = "panel-operation"
const RetireWorker = "retire-managed-resources"
const RepairDefaults = "repair-panel-defaults"
const SetupToken = "setup-token"
const VerifyState = "verify-panel-state"
const maxPayload = 64 << 10

type Invocation struct {
	Args                        []string
	Settings                    map[string]string
	Directory, Platform, Branch string
}

func Supported(cmd string, selected uint) bool {
	return platformCommand(cmd) && (cmd != "reconcile-managed" || selected != 0)
}

func platformCommand(cmd string) bool {
	switch cmd {
	case "runtime", "deploy", "health-check", "reconcile-managed", "inventory", SetupToken, VerifyState, RepairDefaults:
		return true
	}
	return false
}

func Installed() bool {
	exe, err := os.Executable()
	return err == nil && exe == installed
}

func Read() (Invocation, error) {
	if err := panellistener.CheckController(); err != nil {
		return Invocation{}, err
	}
	req, err := decode(os.Stdin)
	if err != nil {
		return Invocation{}, err
	}
	err = installSettings(req.Settings)
	req.Settings = nil
	return req, err
}

func installSettings(values map[string]string) error {
	syscall.Umask(0077)
	for key, value := range values {
		if err := os.Setenv(key, value); err != nil {
			return err
		}
	}
	return nil
}

// Retirement has a dedicated entry point. The ordinary platform command
// decoder must never accept an invocation that removes all sites.
func RunRetirement() error {
	if os.Geteuid() != 0 {
		return errors.New("installed teardown requires root")
	}
	uid, err := panelidentity.UID()
	if err != nil {
		return err
	}
	values, err := godotenv.Read("/etc/deploycp/config.env")
	if err != nil {
		return errors.New("could not read installed configuration")
	}
	filterSettings(values)
	data, err := json.Marshal(values)
	if err != nil || len(data) > maxPayload {
		return errors.New("invalid retirement configuration")
	}
	return workerCommand(data, uid, RetireWorker).Run()
}

func ReadRetirement() error {
	if err := panellistener.CheckController(); err != nil {
		return err
	}
	data, err := io.ReadAll(io.LimitReader(os.Stdin, maxPayload+1))
	var settings map[string]string
	if err != nil || len(data) > maxPayload || json.Unmarshal(data, &settings) != nil || settings["SQLITE_PATH"] == "" || settings["SESSION_SECRET"] == "" {
		return errors.New("invalid retirement configuration")
	}
	filterSettings(settings)
	return installSettings(settings)
}

func decode(input io.Reader) (Invocation, error) {
	var req Invocation
	data, err := io.ReadAll(io.LimitReader(input, maxPayload+1))
	if err != nil || len(data) > maxPayload || json.Unmarshal(data, &req) != nil || len(req.Args) == 0 || !platformCommand(req.Args[0]) {
		return Invocation{}, errors.New("invalid platform command")
	}
	return req, nil
}

// setpriv is part of the required util-linux package. The CLI can
// therefore work on minimal systemd hosts without a running D-Bus daemon.
// Send configuration over stdin, never via privileged command arguments.
func command(data []byte, uid uint32) *exec.Cmd {
	return workerCommand(data, uid, Worker)
}

func workerCommand(data []byte, uid uint32, worker string) *exec.Cmd {
	id := strconv.FormatUint(uint64(uid), 10)
	c := exec.Command("/usr/bin/setpriv", "--reuid="+id, "--regid="+panelidentity.Controller,
		"--clear-groups", "--no-new-privs", "--bounding-set=-all",
		"--inh-caps=-all", "--ambient-caps=-all", "--", installed, worker)
	c.Dir = "/opt/deploycp"
	c.Env = []string{"PATH=/usr/bin:/bin", "LANG=C", "HOME=/nonexistent"}
	c.Stdin = bytes.NewReader(data)
	c.Stdout, c.Stderr = os.Stdout, os.Stderr
	return c
}

func filterSettings(values map[string]string) {
	for _, key := range []string{"MARIADB_ADMIN_PASSWORD", "POSTGRES_ADMIN_PASSWORD", "HOME", "PATH", "DEPLOYCP_ENV_FILE"} {
		delete(values, key)
	}
}

func Run(args []string, inspect bool) error {
	if os.Geteuid() != 0 {
		return errors.New("run the installed platform command with sudo")
	}
	if len(args) == 0 || !platformCommand(strings.ToLower(strings.TrimSpace(args[0]))) {
		return errors.New("invalid platform command")
	}
	req := Invocation{Args: append([]string(nil), args...)}
	req.Args[0] = strings.ToLower(strings.TrimSpace(req.Args[0]))
	uid, err := panelidentity.UID()
	if err != nil {
		return err
	}
	req.Settings, err = godotenv.Read("/etc/deploycp/config.env")
	if err != nil {
		return errors.New("could not read installed configuration")
	}
	if inspect {
		req.Settings = inspectionSettings(req.Settings)
	} else {
		filterSettings(req.Settings)
		req.Directory, err = os.Getwd()
		if err != nil {
			return err
		}
		req.Platform, req.Branch = os.Getenv("DEPLOYCP_PLATFORM"), os.Getenv("DEPLOYCP_BRANCH")
	}
	data, err := json.Marshal(req)
	if err != nil {
		return err
	}
	if len(data) > maxPayload {
		return errors.New("platform command exceeds input limit")
	}
	return command(data, uid).Run()
}

func inspectionSettings(values map[string]string) map[string]string {
	return map[string]string{"SQLITE_PATH": values["SQLITE_PATH"], "PLATFORM_MODE": values["PLATFORM_MODE"]}
}
