package panellistener

import (
	"context"
	"deploycp/internal/ingress"
	"deploycp/internal/panelidentity"
	"errors"
	"github.com/valyala/fasthttp"
	"net"
	"os"
	"sync"
)

// CheckController runs before loading settings or opening panel data.
func CheckController() error {
	uid, err := panelidentity.UID()
	if err != nil || int(uid) != os.Geteuid() || !ingress.Restricted() {
		return errors.New("invalid controller privileges")
	}
	return nil
}

// Control is the only process that builds the HTTP application. Its runtime
// directory is owned by systemd's dedicated service user.
func Control(ctx context.Context, addr, worker string, h fasthttp.RequestHandler) error {
	uid, err := panelidentity.UID()
	if err != nil || int(uid) != os.Geteuid() || !ingress.Restricted() {
		return errors.New("invalid controller privileges")
	}
	cred, err := credentials(worker)
	if err != nil || cred.Uid == uid {
		return errors.New("invalid ingress account")
	}
	l, err := net.ListenUnix("unix", &net.UnixAddr{Net: "unix", Name: ingress.ControllerSocket})
	if err != nil {
		return err
	}
	defer l.Close()
	// Only the ingress UID may send frames, regardless of socket permissions.
	if err = os.Chmod(ingress.ControllerSocket, 0666); err != nil {
		return err
	}
	if err = os.WriteFile(ingress.BindFile, []byte(addr), 0644); err != nil {
		return err
	}
	if err = os.Chmod(ingress.BindFile, 0644); err != nil {
		return err
	}
	stop := context.AfterFunc(ctx, func() { l.Close() })
	defer stop()
	var active sync.WaitGroup
	defer active.Wait()
	var trim ingress.IdleTrim
	slots := make(chan struct{}, 32)
	for {
		c, err := l.AcceptUnix()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		if !ingress.UIDMatches(c, cred.Uid) {
			c.Close()
			continue
		}
		select {
		case slots <- struct{}{}:
			active.Add(1)
			go func() {
				defer active.Done()
				defer func() { <-slots }()
				defer c.Close()
				trim.Begin()
				defer trim.End()
				handle(c, h)
			}()
		default:
			c.Close()
		}
	}
}
