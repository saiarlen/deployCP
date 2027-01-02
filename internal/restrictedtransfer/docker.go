package restrictedtransfer

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"regexp"
	"strings"
	"time"
)

type dockerRead struct {
	Status  bool
	Service string
	Lines   int
	Since   int64
}

var dockerService = regexp.MustCompile("^[a-z0-9][a-z0-9_-]{0,47}$")
var usage = errors.New("usage: deploycp status | deploycp logs [--service NAME] [--since 24h] [--tail 100|500|1000] [--follow]")

func (r dockerRead) valid() bool {
	if r.Status {
		return r == (dockerRead{Status: true})
	}
	return (r.Service == "" || dockerService.MatchString(r.Service)) && (r.Lines == 100 || r.Lines == 500 || r.Lines == 1000) && r.Since >= 0 && r.Since <= time.Now().Unix()
}
func parseDockerRead(args []string) (dockerRead, bool, error) {
	if len(args) == 1 && args[0] == "status" {
		return dockerRead{Status: true}, false, nil
	}
	var r dockerRead
	if len(args) == 0 || args[0] != "logs" {
		return r, false, usage
	}
	flags := flag.NewFlagSet("logs", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.StringVar(&r.Service, "service", "", "")
	flags.IntVar(&r.Lines, "tail", 100, "")
	since := flags.Duration("since", 0, "")
	follow := flags.Bool("follow", false, "")
	if flags.Parse(args[1:]) != nil || flags.NArg() > 0 || *since < 0 || *since > 365*24*time.Hour {
		return r, false, usage
	}
	if *since > 0 {
		r.Since = time.Now().Add(-*since).Unix()
	}
	if !r.valid() {
		return r, false, usage
	}
	return r, *follow, nil
}
func runDockerRead(args []string, out io.Writer) error {
	if len(args) < 2 {
		return usage
	}
	req, follow, err := parseDockerRead(args[1:])
	if err != nil {
		return err
	}
	previous := ""
	for {
		conn, err := net.DialTimeout("unix", args[0], 3*time.Second)
		if err != nil {
			return err
		}
		_ = conn.SetDeadline(time.Now().Add(32 * time.Second))
		var resp runtimeControlResponse
		err = json.NewEncoder(conn).Encode(runtimeControlRequest{Docker: &req})
		if err == nil {
			err = json.NewDecoder(io.LimitReader(conn, 256<<10)).Decode(&resp)
		}
		conn.Close()
		if err != nil {
			return err
		}
		if resp.Error != "" {
			return errors.New(resp.Error)
		}
		current := strings.TrimSuffix(resp.Output, "\n")
		fresh := current
		// Docker timestamps distinguish repeated messages in overlapping tails.
		if previous != "" {
			last := previous[strings.LastIndex(previous, "\n")+1:]
			if i := strings.LastIndex("\n"+current+"\n", "\n"+last+"\n"); i >= 0 {
				fresh = current[min(len(current), i+len(last)+1):]
			}
		}
		if fresh != "" {
			if _, err = fmt.Fprintln(out, fresh); err != nil {
				return err
			}
		}
		if !follow {
			return nil
		}
		previous = current
		time.Sleep(3 * time.Second)
	}
}
