//go:build !linux

package panellistener

import (
	"context"
	"errors"
	"github.com/valyala/fasthttp"
)

var errUnsupported = errors.New("the dedicated panel listener requires Linux")

func CheckController() error                                                 { return errUnsupported }
func Control(context.Context, string, string, fasthttp.RequestHandler) error { return errUnsupported }
