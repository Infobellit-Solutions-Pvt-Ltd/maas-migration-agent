// Package catalogs embeds versioned profile-mapping catalogs.
package catalogs

import "embed"

// HyperV holds the versioned Hyper-V profile, guest OS and readiness catalogs.
//
//go:embed hyperv/*.yml
var HyperV embed.FS
