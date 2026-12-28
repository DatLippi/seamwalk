package portal

import (
	"context"
)

// Info is what the desktop offers, for `seamwalk check`.
type Info struct {
	Portal   bool // it can inject and capture
	Remember bool // it remembers the permission for capturing (InputCapture from version 2)
	Named    bool // it knows seamwalk by name (installed seamwalk.desktop)
}

// Probe looks at the portals without asking the user. address "" = the session bus.
func Probe(ctx context.Context, address string) (Info, error) {
	in := Info{Named: true}
	b, err := connect(ctx, address, func(string, ...any) { in.Named = false }) // the only thing connect reports
	if err != nil {
		return Info{}, err
	}
	defer b.close()
	r, err := b.version(ctx, remoteIf)
	if err != nil {
		return Info{}, err
	}
	c, err := b.version(ctx, captureIf)
	if err != nil {
		return Info{}, err
	}
	in.Portal, in.Remember = offered(remote, r) && offered(capture, c), c >= rememberFrom
	return in, nil
}

// rememberFrom is the version of InputCapture that hands out restore tokens.
const rememberFrom = 2

// offered says whether a portal of this version is enough; RemoteDesktop has EI from version 2.
func offered(k kind, version uint32) bool { return version >= 2 || k == capture && version == 1 }
