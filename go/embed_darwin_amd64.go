//go:build !cgo || edbe_purego

package edbe

import "embed"

// the engine for this platform, put here by ./build.sh release: the shared library, loaded
// through purego (the static one in static/ is linked by cgo instead)
//
//go:embed all:lib/darwin_amd64
var embedded embed.FS
