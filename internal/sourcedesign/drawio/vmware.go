package drawio

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"strings"

	sdvmware "github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/sourcedesign/vmware"
)

const vmwareRendererVersion = "source-design-drawio-vmware-v1"

// RenderVMware renders a VMware source topology as Draw.io XML.
// The Classic renderer is unchanged.
func RenderVMware(ctx context.Context, topo sdvmware.Topology) (xmlText, sha, rulesSHA, version string, err error) {
	if err := ctx.Err(); err != nil {
		return "", "", "", "", err
	}
	columns := []string{
		sdvmware.KindVCenter, sdvmware.KindDatacenter, sdvmware.KindCluster, sdvmware.KindHost,
		sdvmware.KindVM, sdvmware.KindDisk, sdvmware.KindDatastore, sdvmware.KindSwitch,
		sdvmware.KindNetwork, sdvmware.KindNIC,
	}
	colIndex := map[string]int{}
	for i, k := range columns {
		colIndex[k] = i
	}
	cells := []cell{
		{ID: "0"},
		{ID: "1", Parent: "0"},
	}
	row := map[string]int{}
	cellByKey := map[string]string{}
	for _, e := range topo.Entities {
		col, ok := colIndex[e.Kind]
		if !ok {
			col = len(columns)
		}
		y := 40 + row[e.Kind]*110
		row[e.Kind]++
		key := sdvmware.Key(e.Kind, e.ID)
		id := "vmw-" + shortDigest(key)
		cellByKey[key] = id
		label := vmwareLabel(e)
		style := "rounded=1;whiteSpace=wrap;html=1;fillColor=#f4f4f4;strokeColor=#8d8d8d;"
		switch e.Kind {
		case sdvmware.KindVCenter:
			style = "rounded=1;whiteSpace=wrap;html=1;fillColor=#dae8fc;strokeColor=#6c8ebf;"
		case sdvmware.KindVM:
			style = "rounded=1;whiteSpace=wrap;html=1;fillColor=#d5e8d4;strokeColor=#82b366;"
		case sdvmware.KindDatastore, sdvmware.KindDisk:
			style = "shape=cylinder3;whiteSpace=wrap;html=1;boundedLbl=1;backgroundOutline=1;size=10;fillColor=#fff2cc;strokeColor=#d6b656;"
		case sdvmware.KindSwitch, sdvmware.KindNetwork, sdvmware.KindNIC:
			style = "rounded=1;whiteSpace=wrap;html=1;fillColor=#e1d5e7;strokeColor=#9673a6;"
		}
		if e.Origin == "USER" {
			style += "dashed=1;"
		}
		cells = append(cells, cell{
			ID: id, Parent: "1", Value: label, Style: style, Vertex: "1", ResourceKey: key,
			Geometry: &geometry{X: 30 + col*210, Y: y, Width: 180, Height: 80, As: "geometry"},
		})
	}
	for i, rel := range topo.Relationships {
		src, ok1 := cellByKey[rel.From]
		dst, ok2 := cellByKey[rel.To]
		if !ok1 || !ok2 {
			continue
		}
		cells = append(cells, cell{
			ID: fmt.Sprintf("vmw-edge-%d-%s", i, shortDigest(rel.From+rel.To+rel.Kind)),
			Parent: "1", Edge: "1", Source: src, Target: dst, Value: rel.Kind,
			Style: "endArrow=open;html=1;rounded=0;fontSize=9;", Relationship: rel.Kind,
			Geometry: &geometry{Relative: "1", As: "geometry"},
		})
	}
	maxRows := 1
	for _, n := range row {
		if n > maxRows {
			maxRows = n
		}
	}
	rulesHash := digest("vmware-source-design-diagram-v1")
	doc := document{
		Rules: rulesHash, Version: vmwareRendererVersion,
		Pages: []page{{
			ID: "vmware-source", Name: "VMware Source Design",
			Graph: graph{Width: 30 + len(columns)*210 + 40, Height: 80 + maxRows*110, Cells: cells},
		}},
	}
	var output strings.Builder
	output.WriteString(xml.Header)
	enc := xml.NewEncoder(&output)
	if err := enc.Encode(doc); err != nil {
		return "", "", "", "", err
	}
	text := output.String()
	return text, digest(text), rulesHash, vmwareRendererVersion, nil
}

func vmwareLabel(e sdvmware.Entity) string {
	lines := []string{e.Kind + ": " + e.Name}
	if e.Kind == sdvmware.KindVM {
		if e.CPU != nil {
			lines = append(lines, fmt.Sprintf("vCPU %d", *e.CPU))
		}
		if e.MemoryMiB != nil {
			lines = append(lines, fmt.Sprintf("Memory %d MiB", *e.MemoryMiB))
		}
		if e.GuestOS != "" {
			lines = append(lines, e.GuestOS)
		}
		if e.Firmware != "" {
			lines = append(lines, "Firmware "+e.Firmware)
		}
	}
	if e.VLANID != nil {
		lines = append(lines, fmt.Sprintf("VLAN %d", *e.VLANID))
	}
	if e.SwitchType != "" {
		lines = append(lines, e.SwitchType+" switch")
	}
	if e.CapacityGB != nil {
		lines = append(lines, fmt.Sprintf("%.1f GB", *e.CapacityGB))
	}
	if e.Network != "" {
		lines = append(lines, "Port group "+e.Network)
	}
	if e.Origin == "USER" {
		lines = append(lines, "USER")
	}
	lines = append(lines, "id "+e.ID)
	return strings.Join(lines, "\n")
}

func shortDigest(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:8])
}
