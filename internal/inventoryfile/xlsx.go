package inventoryfile

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
)

func parseXLSX(data []byte, accountIDOverride int64) (stageagent.InventoryImport, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return stageagent.InventoryImport{}, fmt.Errorf("%w: not xlsx", ErrUnsupported)
	}
	ss, err := readSharedStrings(zr)
	if err != nil {
		return stageagent.InventoryImport{}, err
	}
	sheets, err := listSheets(zr)
	if err != nil {
		return stageagent.InventoryImport{}, err
	}

	accountID := accountIDOverride
	exportedAt := defaultExportedAt()
	parsed := map[string][][]string{}
	for name, target := range sheets {
		rows, err := readSheetRows(zr, "xl/"+strings.TrimPrefix(target, "/"), ss)
		if err != nil {
			return stageagent.InventoryImport{}, err
		}
		parsed[name] = rows
		if strings.Contains(strings.ToLower(name), "overview") {
			id, at := parseOverview(rows)
			if id > 0 && accountID <= 0 {
				accountID = id
			}
			if at != "" {
				exportedAt = at
			}
		}
	}
	if accountID <= 0 {
		return stageagent.InventoryImport{}, fmt.Errorf("%w: account_id required (Overview has no numeric Account ID)", ErrInvalid)
	}

	resources := []classic.Resource{}
	hasGatewayFirewall := false
	// Deterministic order: devices → gateways (firewall) → security groups only if no gateway FW.
	orderedNames := make([]string, 0, len(parsed))
	for name := range parsed {
		orderedNames = append(orderedNames, name)
	}
	sort.Slice(orderedNames, func(i, j int) bool {
		rank := func(n string) int {
			l := strings.ToLower(n)
			switch {
			case strings.Contains(l, "device inventory") && strings.Contains(l, "virtual"):
				return 1
			case strings.Contains(l, "device inventory") && strings.Contains(l, "bare"):
				return 2
			case strings.Contains(l, "gateway"):
				return 3
			case strings.Contains(l, "security"):
				return 4
			default:
				return 9
			}
		}
		ri, rj := rank(orderedNames[i]), rank(orderedNames[j])
		if ri != rj {
			return ri < rj
		}
		return orderedNames[i] < orderedNames[j]
	})
	for _, name := range orderedNames {
		rows := parsed[name]
		lname := strings.ToLower(name)
		switch {
		case strings.Contains(lname, "device inventory") && strings.Contains(lname, "virtual"):
			resources = append(resources, mapDeviceRows(rows, accountID, false)...)
		case strings.Contains(lname, "device inventory") && strings.Contains(lname, "bare"):
			resources = append(resources, mapDeviceRows(rows, accountID, true)...)
		case strings.Contains(lname, "gateway"):
			gw := mapGatewayRows(rows, accountID)
			resources = append(resources, gw...)
			for _, r := range gw {
				if r.Kind == "firewall" {
					hasGatewayFirewall = true
				}
			}
		case strings.Contains(lname, "security") && !hasGatewayFirewall:
			resources = append(resources, mapSecurityGroupRows(rows, accountID)...)
		}
	}

	if len(resources) == 0 {
		return stageagent.InventoryImport{}, fmt.Errorf("%w: no device rows", ErrInvalid)
	}

	// Stamp account and derive VLAN/subnet from device + gateway facts.
	for i := range resources {
		if resources[i].Kind != "managed_service" {
			resources[i].AccountID = accountID
		}
	}
	resources = deriveNetwork(resources, accountID)
	inv := finalizeInventory(classic.Inventory{Resources: resources, SubnetScope: true})
	return stageagent.InventoryImport{
		SchemaVersion: stageagent.SchemaInventoryImport,
		AccountID:     accountID,
		ExportedAt:    exportedAt,
		Inventory:     inv,
	}, nil
}

func parseOverview(rows [][]string) (accountID int64, exportedAt string) {
	digit := regexp.MustCompile(`\d+`)
	for _, row := range rows {
		if len(row) < 2 {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(row[0]))
		val := strings.TrimSpace(row[1])
		if strings.HasPrefix(key, "account id") {
			if n, err := strconv.ParseInt(val, 10, 64); err == nil {
				accountID = n
			} else if m := digit.FindString(val); m != "" {
				// Non-numeric labels like BMind-2026 are not SoftLayer ids; leave 0.
				_ = m
			}
		}
		if strings.HasPrefix(key, "generated") && val != "" {
			exportedAt = val
		}
	}
	return
}

func mapDeviceRows(rows [][]string, accountID int64, bareMetal bool) []classic.Resource {
	if len(rows) == 0 {
		return nil
	}
	idx := headerIndex(rows[0])
	out := []classic.Resource{}
	for _, row := range rows[1:] {
		id := cell(row, idx, "id")
		typ := strings.ToLower(cell(row, idx, "type attribute"))
		if id == "" || typ == "" {
			continue
		}
		if typ == "gateway" {
			continue // gateways sheet is authoritative
		}
		host := cell(row, idx, "hostname")
		domain := cell(row, idx, "domain")
		name := host
		if domain != "" && host != "" {
			name = host + "." + domain
		}
		dc := cell(row, idx, "datacenter")
		osName := cell(row, idx, "os")
		osVer := osName
		pub := na(cell(row, idx, "public ip"))
		priv := na(cell(row, idx, "private ip"))
		pubVLAN := extractVLANID(cell(row, idx, "public vlan"))
		privVLAN := extractVLANID(cell(row, idx, "private vlan"))
		vlans := []string{}
		for _, v := range []string{privVLAN, pubVLAN} {
			if v != "" {
				vlans = append(vlans, v)
			}
		}
		cpu := parseCPU(cell(row, idx, "core count"))
		mem := parseMemMB(cell(row, idx, "memory"))
		disks := parseDisks(cell(row, idx, "block devices"))
		kind := "vm"
		if bareMetal || typ == "baremetalserver" {
			kind = "hardware"
		}
		r := classic.Resource{
			Kind: kind, ID: id, AccountID: accountID, Name: name, DataCenter: dc,
			OS: osName, OSVersion: osVer, PublicIP: pub, PrivateIP: priv, VLANIDs: vlans,
			CPU: cpu, MemoryMB: mem, Disks: disks,
		}
		if kind == "hardware" && cpu != nil {
			r.ProcessorCount = cpu
		}
		out = append(out, r)
	}
	return out
}

func mapGatewayRows(rows [][]string, accountID int64) []classic.Resource {
	if len(rows) == 0 {
		return nil
	}
	// First table header is row 0; stop before GRE Tunnel Details section.
	idx := headerIndex(rows[0])
	out := []classic.Resource{}
	var fwRules []classic.FirewallRule
	var fwVLANs []string
	fwDC := ""
	for _, row := range rows[1:] {
		if len(row) == 0 {
			continue
		}
		if strings.Contains(strings.ToLower(row[0]), "gre tunnel") {
			break
		}
		name := cell(row, idx, "gateway name")
		if name == "" {
			continue
		}
		dc := cell(row, idx, "location")
		pub := na(cell(row, idx, "public ip"))
		privField := cell(row, idx, "private ip / vlan")
		ip, cidr, vlanID := parseGatewayPrivate(privField)
		mgmt := na(cell(row, idx, "management ip"))
		if ip == "" {
			if m := reIPv4.FindStringSubmatch(mgmt); len(m) == 2 {
				ip = m[1]
			}
		}
		vlans := []string{}
		if vlanID != "" {
			vlans = []string{vlanID}
			fwVLANs = append(fwVLANs, vlanID)
		}
		id := name
		out = append(out, classic.Resource{
			Kind: "gateway", ID: id, AccountID: accountID, Name: name, DataCenter: dc,
			PublicIP: pub, PrivateIP: ip, VLANIDs: vlans, Network: cidr,
		})
		if cidr != "" {
			// subnet derived later
			_ = cidr
		}
		nat := cell(row, idx, "nat rules")
		fwRules = append(fwRules, firewallRulesFromNAT(nat)...)
		if fwDC == "" {
			fwDC = dc
		}
	}
	if len(fwRules) > 0 {
		out = append(out, classic.Resource{
			Kind: "firewall", ID: "fw-vyatta", AccountID: accountID, Name: "vyatta-firewall",
			DataCenter: fwDC, VLANIDs: unique(fwVLANs), FirewallRules: fwRules,
		})
	}
	return out
}

func mapSecurityGroupRows(rows [][]string, accountID int64) []classic.Resource {
	// Prefer NAT/firewall rules from gateways; still record SG identities as firewall metadata if no rules yet.
	start := 0
	for i, row := range rows {
		if len(row) > 0 && strings.EqualFold(strings.TrimSpace(row[0]), "Security Group Id") {
			start = i
			break
		}
	}
	if start >= len(rows) {
		return nil
	}
	idx := headerIndex(rows[start])
	out := []classic.Resource{}
	for _, row := range rows[start+1:] {
		id := cell(row, idx, "security group id")
		name := cell(row, idx, "name")
		if id == "" {
			continue
		}
		out = append(out, classic.Resource{
			Kind: "firewall", ID: id, AccountID: accountID, Name: name,
			FirewallRules: []classic.FirewallRule{{
				ID: id + "-allow", Action: "permit", Protocol: "any", Status: "active",
				SourceIPAddress: "0.0.0.0", DestinationIPAddress: "0.0.0.0",
			}},
		})
	}
	return out
}

func deriveNetwork(resources []classic.Resource, accountID int64) []classic.Resource {
	out := append([]classic.Resource{}, resources...)
	for _, r := range resources {
		dc := r.DataCenter
		for _, vlanID := range r.VLANIDs {
			ensureVLAN(&out, accountID, vlanID, dc)
		}
		if r.Kind == "gateway" && r.Network != "" {
			vlanID := ""
			if len(r.VLANIDs) > 0 {
				vlanID = r.VLANIDs[0]
			}
			ensureSubnet(&out, accountID, r.Network, vlanID, dc)
			ensureVLAN(&out, accountID, vlanID, dc)
		}
		// Private IP alone does not give CIDR; skip unless gateway provided it.
	}
	return out
}

func headerIndex(header []string) map[string]int {
	m := map[string]int{}
	for i, h := range header {
		m[strings.ToLower(strings.TrimSpace(h))] = i
	}
	return m
}

func cell(row []string, idx map[string]int, name string) string {
	i, ok := idx[strings.ToLower(name)]
	if !ok || i >= len(row) {
		return ""
	}
	return strings.TrimSpace(row[i])
}

func unique(in []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, s := range in {
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

// --- minimal xlsx reader ---

type xlsxWorkbook struct {
	Sheets struct {
		Sheet []struct {
			Name string `xml:"name,attr"`
			ID   string `xml:"id,attr"`
		} `xml:"sheet"`
	} `xml:"sheets"`
}

type xlsxRels struct {
	Relationships []struct {
		ID     string `xml:"Id,attr"`
		Target string `xml:"Target,attr"`
	} `xml:"Relationship"`
}

func listSheets(zr *zip.Reader) (map[string]string, error) {
	wbData, err := readZipFile(zr, "xl/workbook.xml")
	if err != nil {
		return nil, err
	}
	var wb xlsxWorkbook
	if err := xml.Unmarshal(wbData, &wb); err != nil {
		return nil, err
	}
	relData, err := readZipFile(zr, "xl/_rels/workbook.xml.rels")
	if err != nil {
		return nil, err
	}
	var rels xlsxRels
	if err := xml.Unmarshal(relData, &rels); err != nil {
		return nil, err
	}
	rid := map[string]string{}
	for _, r := range rels.Relationships {
		rid[r.ID] = r.Target
	}
	out := map[string]string{}
	// Re-decode with namespace-aware id attribute.
	dec := xml.NewDecoder(bytes.NewReader(wbData))
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		se, ok := tok.(xml.StartElement)
		if !ok || se.Name.Local != "sheet" {
			continue
		}
		var name, id string
		for _, a := range se.Attr {
			if a.Name.Local == "name" {
				name = a.Value
			}
			if a.Name.Local == "id" {
				id = a.Value
			}
		}
		if name != "" && id != "" {
			out[name] = path.Clean(rid[id])
		}
	}
	return out, nil
}

func readSharedStrings(zr *zip.Reader) ([]string, error) {
	data, err := readZipFile(zr, "xl/sharedStrings.xml")
	if err != nil {
		return []string{}, nil // optional
	}
	type sst struct {
		SI []struct {
			T *string `xml:"t"`
			R []struct {
				T string `xml:"t"`
			} `xml:"r"`
		} `xml:"si"`
	}
	var doc sst
	if err := xml.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	out := make([]string, 0, len(doc.SI))
	for _, si := range doc.SI {
		if si.T != nil {
			out = append(out, *si.T)
			continue
		}
		var b strings.Builder
		for _, r := range si.R {
			b.WriteString(r.T)
		}
		out = append(out, b.String())
	}
	return out, nil
}

func readSheetRows(zr *zip.Reader, name string, shared []string) ([][]string, error) {
	data, err := readZipFile(zr, name)
	if err != nil {
		return nil, err
	}
	type cell struct {
		R string `xml:"r,attr"`
		T string `xml:"t,attr"`
		V string `xml:"v"`
	}
	type row struct {
		C []cell `xml:"c"`
	}
	type worksheet struct {
		SheetData struct {
			Row []row `xml:"row"`
		} `xml:"sheetData"`
	}
	var ws worksheet
	if err := xml.Unmarshal(data, &ws); err != nil {
		return nil, err
	}
	colOf := func(ref string) int {
		n := 0
		for _, c := range ref {
			if c < 'A' || c > 'Z' {
				break
			}
			n = n*26 + int(c-'A'+1)
		}
		return n
	}
	rows := [][]string{}
	for _, r := range ws.SheetData.Row {
		maxCol := 0
		vals := map[int]string{}
		for _, c := range r.C {
			col := colOf(c.R)
			if col > maxCol {
				maxCol = col
			}
			val := c.V
			if c.T == "s" {
				i, _ := strconv.Atoi(c.V)
				if i >= 0 && i < len(shared) {
					val = shared[i]
				}
			}
			vals[col] = val
		}
		line := make([]string, maxCol)
		for i := 1; i <= maxCol; i++ {
			line[i-1] = vals[i]
		}
		rows = append(rows, line)
	}
	return rows, nil
}

func readZipFile(zr *zip.Reader, name string) ([]byte, error) {
	name = strings.TrimPrefix(name, "/")
	for _, f := range zr.File {
		if f.Name == name {
			rc, err := f.Open()
			if err != nil {
				return nil, err
			}
			defer rc.Close()
			return io.ReadAll(rc)
		}
	}
	return nil, fmt.Errorf("%w: missing %s", ErrInvalid, name)
}
