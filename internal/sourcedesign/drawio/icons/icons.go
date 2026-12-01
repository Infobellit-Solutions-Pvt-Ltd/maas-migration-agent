// Package icons embeds the supplied architecture icons used in source diagrams.
package icons

import (
	_ "embed"
	"encoding/base64"
)

// These assets are copied unchanged from source design/design/diagram/icons/.
//
//go:embed assets/server.svg
var serverSVG string

//go:embed assets/baremetal.svg
var bareMetalSVG string

//go:embed assets/network.svg
var networkSVG string

//go:embed assets/storage.svg
var storageSVG string

//go:embed assets/router.svg
var routerSVG string

//go:embed assets/gateway.svg
var gatewaySVG string

//go:embed assets/loadbalancer.svg
var loadBalancerSVG string

var (
	routerImage       = imageURI(routerSVG)
	gatewayImage      = imageURI(gatewaySVG)
	loadBalancerImage = imageURI(loadBalancerSVG)
	serverImage       = imageURI(serverSVG)
	bareMetalImage    = imageURI(bareMetalSVG)
	networkImage      = imageURI(networkSVG)
	storageImage      = imageURI(storageSVG)
)

// ForResource returns a locally embedded icon for an observed resource category.
// Unknown categories have no icon; names and OS values never infer router roles.
func ForResource(kind string) string {
	switch kind {
	case "vm":
		return serverImage
	case "hardware":
		return bareMetalImage
	case "router":
		return routerImage
	case "gateway":
		return gatewayImage
	case "adc", "load_balancer":
		return loadBalancerImage
	case "vlan", "subnet", "firewall", "managed_service":
		return networkImage
	case "storage":
		return storageImage
	default:
		return ""
	}
}

// IsReviewed accepts only the exact embedded assets, never URLs or arbitrary SVG.
func IsReviewed(image string) bool {
	return image == routerImage || image == gatewayImage || image == loadBalancerImage || image == serverImage || image == bareMetalImage || image == networkImage || image == storageImage
}

func imageURI(svg string) string {
	// Draw.io style entries are semicolon-separated. Its embedded SVG convention
	// omits the standard ;base64 marker, as in the supplied reference renderer.
	return "data:image/svg+xml," + base64.StdEncoding.EncodeToString([]byte(svg))
}
