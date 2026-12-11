package targetdesign

import (
	"bytes"
	"embed"
	"encoding/json"
	"encoding/xml"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const iconLimit = 64 << 10

// Bundled originals provide offline defaults; paths/digests are in the reviewed manifest.
//
//go:embed assets/svg
var bundledIcons embed.FS

var localSVGReference = regexp.MustCompile(`^url\(#[A-Za-z_][A-Za-z0-9_.-]*\)$`)
var localSVGFragment = regexp.MustCompile(`^#[A-Za-z_][A-Za-z0-9_.-]*$`)

var iconNames = []string{
	"cloud", "region", "vpc", "zone", "subnet", "vsi", "nic", "acl", "sg", "pgw", "fip", "internet",
	"tgw", "tgw_vpc", "load_balancer", "block_storage", "file_storage", "bare_metal", "vsi_classic",
}

type iconAsset struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}
type iconManifest struct {
	Source   string               `json:"source"`
	Revision string               `json:"revision"`
	Icons    map[string]iconAsset `json:"icons"`
}

func iconDigests(icons map[string][]byte) map[string]string {
	hashes := map[string]string{}
	for key, data := range icons {
		hashes[key] = digest(data)
	}
	return hashes
}
func loadIcons(directory string, mapping []byte) (map[string][]byte, []string, error) {
	var manifest iconManifest
	dec := json.NewDecoder(bytes.NewReader(mapping))
	dec.DisallowUnknownFields()
	if dec.Decode(&manifest) != nil || manifest.Source != "https://github.com/IBM-Cloud/architecture-icons" || manifest.Revision == "" {
		return nil, nil, ErrReferences
	}
	var extra any
	if dec.Decode(&extra) != io.EOF {
		return nil, nil, ErrReferences
	}
	icons := map[string][]byte{}
	var root *os.Root
	if directory != "" {
		root, _ = os.OpenRoot(directory)
	}
	if root != nil {
		defer func() { _ = root.Close() }()
	}
	for _, name := range iconNames {
		asset, exists := manifest.Icons[name]
		if !exists || !filepath.IsLocal(asset.Path) || strings.Contains(asset.Path, "\\") || len(asset.SHA256) != 64 {
			continue
		}
		var data []byte
		var err error
		if directory == "" {
			data, err = bundledIcons.ReadFile("assets/" + asset.Path)
		} else if root != nil {
			data, err = readLocal(root, asset.Path, iconLimit)
		} else {
			continue
		}
		if err != nil || len(data) > iconLimit || digest(data) != asset.SHA256 || !safeSVG(data) {
			continue
		}
		icons[name] = data
	}
	var warnings []string
	if len(icons) < len(iconNames) {
		warnings = append(warnings, "Some IBM icons are unavailable or unsafe; labeled shapes are used instead.")
	}
	return icons, warnings, nil
}

// Only self-contained vector geometry is accepted; no CSS, scripts or external references.
func safeSVG(data []byte) bool {
	elements := map[string]bool{"svg": true, "g": true, "path": true, "rect": true, "circle": true, "ellipse": true, "line": true, "polyline": true, "polygon": true, "title": true, "desc": true, "defs": true, "mask": true, "clipPath": true, "use": true}
	attributes := map[string]bool{"xmlns": true, "viewBox": true, "width": true, "height": true, "x": true, "y": true, "x1": true, "x2": true, "y1": true, "y2": true, "cx": true, "cy": true, "r": true, "rx": true, "ry": true, "d": true, "points": true, "fill": true, "fill-rule": true, "stroke": true, "stroke-width": true, "stroke-linecap": true, "stroke-linejoin": true, "stroke-miterlimit": true, "clip-rule": true, "opacity": true, "fill-opacity": true, "stroke-opacity": true, "transform": true, "id": true, "version": true, "mask": true, "clip-path": true, "maskUnits": true, "maskContentUnits": true, "clipPathUnits": true}
	decoder := xml.NewDecoder(bytes.NewReader(data))
	depth, roots := 0, 0
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			return depth == 0 && roots == 1 && validSVGReferences(data)
		}
		if err != nil {
			return false
		}
		switch value := token.(type) {
		case xml.StartElement:
			if depth == 0 {
				roots++
				if value.Name.Local != "svg" {
					return false
				}
			}
			depth++
			if depth > 32 || !elements[value.Name.Local] || (value.Name.Space != "" && value.Name.Space != "http://www.w3.org/2000/svg") {
				return false
			}
			for _, attr := range value.Attr {
				if attr.Name.Space == "xmlns" && attr.Name.Local == "xlink" && attr.Value == "http://www.w3.org/1999/xlink" {
					continue
				}
				if attr.Name.Local == "href" && (attr.Name.Space == "" || attr.Name.Space == "http://www.w3.org/1999/xlink") {
					if !localSVGFragment.MatchString(attr.Value) {
						return false
					}
					continue
				}
				if !attributes[attr.Name.Local] || attr.Name.Space != "" {
					return false
				}
				if localSVGReference.MatchString(attr.Value) {
					continue
				}
				text := strings.ToLower(attr.Value)
				if attr.Name.Local != "xmlns" && (strings.Contains(text, "url") || strings.Contains(text, ":") || strings.Contains(text, "&")) {
					return false
				}
				if attr.Name.Local == "xmlns" && attr.Value != "http://www.w3.org/2000/svg" {
					return false
				}
			}
		case xml.EndElement:
			depth--
		case xml.Directive:
			return false
		case xml.ProcInst:
			if value.Target != "xml" {
				return false
			}
		case xml.CharData:
			if depth == 0 && strings.TrimSpace(string(value)) != "" {
				return false
			}
		}
	}
}

// Reject dangling/cyclic local references and bound expanded geometry as well as bytes.
func validSVGReferences(data []byte) bool {
	decoder := xml.NewDecoder(bytes.NewReader(data))
	ids := map[string]int{}
	edges := map[string][]string{}
	var stack, targets []string
	nodes := 0
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return false
		}
		switch value := token.(type) {
		case xml.StartElement:
			nodes++
			if nodes > 2048 {
				return false
			}
			id := ""
			for _, attr := range value.Attr {
				if attr.Name.Local == "id" {
					id = attr.Value
					ids[id]++
				}
			}
			stack = append(stack, id)
			for _, attr := range value.Attr {
				target := ""
				if attr.Name.Local == "href" {
					target = strings.TrimPrefix(attr.Value, "#")
				}
				if localSVGReference.MatchString(attr.Value) {
					target = strings.TrimSuffix(strings.TrimPrefix(attr.Value, "url(#"), ")")
				}
				if target != "" {
					targets = append(targets, target)
					for _, ancestor := range stack {
						if ancestor != "" {
							edges[ancestor] = append(edges[ancestor], target)
						}
					}
				}
			}
		case xml.EndElement:
			stack = stack[:len(stack)-1]
		}
	}
	for _, target := range targets {
		if ids[target] != 1 {
			return false
		}
	}
	active := map[string]bool{}
	expanded := 0
	var visit func(string) bool
	visit = func(id string) bool {
		expanded++
		if active[id] || expanded > 10000 {
			return false
		}
		active[id] = true
		for _, target := range edges[id] {
			if !visit(target) {
				return false
			}
		}
		delete(active, id)
		return true
	}
	for id := range ids {
		if !visit(id) {
			return false
		}
	}
	return true
}
