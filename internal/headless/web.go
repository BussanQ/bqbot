package headless

import (
	"flag"
	"fmt"
	"io"

	"bqbot/internal/service"
)

// webCommand administers the paired client gateway through local service discovery.
func webCommand(args []string, api *service.Client, out, stderr io.Writer) int {
	usage := func() int {
		fmt.Fprintln(stderr, "usage: bqbot web status | enable [--proxy] HTTPS_ORIGIN | disable | revoke | pair")
		return 2
	}
	if len(args) == 0 {
		return usage()
	}
	var result any
	var err error
	switch args[0] {
	case "enable":
		flags := flag.NewFlagSet("web enable", flag.ContinueOnError)
		flags.SetOutput(stderr)
		proxy := flags.Bool("proxy", false, "forward from an existing HTTPS reverse proxy")
		if flags.Parse(args[1:]) != nil || flags.NArg() != 1 {
			return usage()
		}
		result, err = api.EnableRemoteAccess(flags.Arg(0), *proxy)
	case "status", "disable", "revoke":
		if len(args) != 1 {
			return usage()
		}
		switch args[0] {
		case "status":
			result, err = api.RemoteState()
		case "disable":
			err = api.DisableRemote()
		case "revoke":
			err = api.RevokeRemote()
		}
	case "pair":
		if len(args) != 1 {
			return usage()
		}
		var code string
		code, err = api.PairDevice()
		if err == nil {
			fmt.Fprintln(out, code)
			return 0
		}
	default:
		return usage()
	}
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if result != nil {
		return writeJSON(out, result, stderr)
	}
	return 0
}
