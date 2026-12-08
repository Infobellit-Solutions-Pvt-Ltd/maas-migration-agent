package inventoryfile

import (
	"fmt"
	"strings"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
)

// parseCognosTSV accepts UTF-16 (or UTF-8) tab-separated Cognos exports.
// Multiple logical tables may be concatenated with a blank line then a new header row.
func parseCognosTSV(data []byte, accountIDOverride int64) (stageagent.InventoryImport, error) {
	text := string(data)
	if isUTF16(data) {
		decoded, err := decodeUTF16(data)
		if err != nil {
			return stageagent.InventoryImport{}, err
		}
		text = decoded
	}
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	tables := splitTSVTables(strings.Split(text, "\n"))
	if len(tables) == 0 {
		return stageagent.InventoryImport{}, fmt.Errorf("%w: empty tsv", ErrInvalid)
	}

	accountID := accountIDOverride
	exportedAt := defaultExportedAt()
	for _, table := range tables {
		if len(table) == 0 {
			continue
		}
		headerLine := strings.ToLower(strings.Join(table[0], " "))
		if strings.Contains(headerLine, "account id") || (len(table[0]) > 0 && strings.Contains(table[0][0], "Account")) {
			id, at := parseOverview(table)
			if id > 0 && accountID <= 0 {
				accountID = id
			}
			if at != "" {
				exportedAt = at
			}
		}
	}
	if accountID <= 0 {
		return stageagent.InventoryImport{}, fmt.Errorf("%w: account_id required", ErrInvalid)
	}

	resources := []classic.Resource{}
	hasFW := false
	for _, table := range tables {
		if len(table) == 0 {
			continue
		}
		headerLine := strings.ToLower(strings.Join(table[0], " "))
		switch {
		case strings.Contains(headerLine, "hostname") && strings.Contains(headerLine, "datacenter"):
			bare := strings.Contains(headerLine, "chassis")
			resources = append(resources, mapDeviceRows(table, accountID, bare)...)
		case strings.Contains(headerLine, "gateway name"):
			gw := mapGatewayRows(table, accountID)
			resources = append(resources, gw...)
			for _, r := range gw {
				if r.Kind == "firewall" {
					hasFW = true
				}
			}
		case strings.Contains(headerLine, "security group"):
			if !hasFW {
				resources = append(resources, mapSecurityGroupRows(table, accountID)...)
			}
		}
	}
	if len(resources) == 0 {
		return stageagent.InventoryImport{}, fmt.Errorf("%w: no device rows in tsv", ErrInvalid)
	}
	resources = deriveNetwork(resources, accountID)
	return stageagent.InventoryImport{
		SchemaVersion: stageagent.SchemaInventoryImport,
		AccountID:     accountID,
		ExportedAt:    exportedAt,
		Inventory:     finalizeInventory(classic.Inventory{Resources: resources, SubnetScope: true}),
	}, nil
}

func splitTSVTables(lines []string) [][][]string {
	tables := [][][]string{}
	cur := [][]string{}
	flush := func() {
		if len(cur) > 0 {
			tables = append(tables, cur)
			cur = nil
		}
	}
	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			flush()
			continue
		}
		cur = append(cur, strings.Split(line, "\t"))
	}
	flush()
	return tables
}
