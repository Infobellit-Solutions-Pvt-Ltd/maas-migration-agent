package rvtools

import (
	"sort"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/inventory"
)

// ImportReport is rvtools-import-report.v1.
type ImportReport struct {
	SchemaVersion string `json:"schema_version"`
	Workbook      struct {
		FileName   string `json:"file_name"`
		SHA256     string `json:"sha256"`
		SizeBytes  int    `json:"size_bytes"`
		ArtifactID string `json:"artifact_id,omitempty"`
	} `json:"workbook"`
	RVToolsVersion string `json:"rvtools_version,omitempty"`
	ExportCreated  string `json:"export_created,omitempty"`
	VCenter        string `json:"vcenter,omitempty"`

	DetectedSheets    []string          `json:"detected_sheets"`
	ParsedSheets      []string          `json:"parsed_sheets"`
	MissingSheets     []string          `json:"missing_sheets"`
	UnsupportedSheets []string          `json:"unsupported_sheets"`
	ParsedRowCounts   map[string]int    `json:"parsed_row_counts"`
	EntityCounts      map[string]int    `json:"normalized_entity_counts"`
	JoinQuality       JoinQuality       `json:"join_quality"`
	Duplicates        []string          `json:"duplicates"`
	MissingFields     []string          `json:"missing_required_fields"`
	Warnings          []string          `json:"warnings"`
	Errors            []string          `json:"errors"`
	Completeness      string            `json:"completeness"`
	Provenance        map[string]string `json:"provenance"`
}

// JoinQuality counts child rows matched to VMs by strong IDs or by name.
type JoinQuality struct {
	ChildRows       int `json:"child_rows"`
	JoinedByID      int `json:"joined_by_id"`
	JoinedByName    int `json:"joined_by_name"`
	UnmatchedRows   int `json:"unmatched_rows"`
	VMsWithoutDisks int `json:"vms_without_disks"`
	VMsWithoutNICs  int `json:"vms_without_nics"`
}

var requiredSheets = map[string]bool{"vinfo": true}

// BuildReport summarizes a parsed workbook and its normalized inventory.
func BuildReport(inv *Inventory, det Detection, canon inventory.CanonicalInventory) ImportReport {
	r := ImportReport{
		SchemaVersion:     "rvtools-import-report.v1",
		RVToolsVersion:    inv.Export.RVToolsVersion,
		DetectedSheets:    []string{},
		ParsedSheets:      []string{},
		MissingSheets:     []string{},
		UnsupportedSheets: []string{},
		ParsedRowCounts:   map[string]int{},
		EntityCounts:      map[string]int{},
		Duplicates:        []string{},
		MissingFields:     []string{},
		Warnings:          append([]string{}, inv.Warnings...),
		Errors:            []string{},
		Completeness:      canon.Completeness,
		Provenance: map[string]string{
			"source_kind": inventory.SourceRVTools,
			"workbook":    det.FileName,
			"sha256":      det.SHA256,
		},
	}
	r.Workbook.FileName = det.FileName
	r.Workbook.SHA256 = det.SHA256
	r.Workbook.SizeBytes = det.SizeBytes
	if inv.Export.CreatedAt != nil {
		r.ExportCreated = inv.Export.CreatedAt.UTC().Format("2006-01-02T15:04:05Z")
	}
	if len(inv.Sources) > 0 {
		r.VCenter = firstNonEmpty(inv.Sources[0].FullName, inv.Sources[0].Server)
	}
	known := map[string]bool{}
	for _, s := range inv.Sheets {
		known[normalize(s.Name)] = true
		if !s.Found {
			r.MissingSheets = append(r.MissingSheets, s.Name)
			if requiredSheets[normalize(s.Name)] {
				r.Errors = append(r.Errors, "required sheet "+s.Name+" is missing")
			}
			continue
		}
		if s.Used {
			r.ParsedSheets = append(r.ParsedSheets, s.Name)
		} else {
			r.UnsupportedSheets = append(r.UnsupportedSheets, s.Name)
		}
		r.ParsedRowCounts[s.Name] = s.Rows
		for _, col := range s.MissingColumns {
			r.MissingFields = append(r.MissingFields, s.Name+"."+col)
		}
	}
	r.DetectedSheets = append(r.DetectedSheets, det.Sheets...)
	for _, e := range canon.Entities {
		r.EntityCounts[e.Kind]++
	}
	for _, f := range canon.Findings {
		switch f.Code {
		case "duplicate_vm", "ambiguous_vm_name":
			r.Duplicates = append(r.Duplicates, f.Message)
		case "missing_cpu", "missing_memory", "missing_guest_os", "missing_disks":
			r.MissingFields = append(r.MissingFields, f.Message)
		}
	}

	keys := map[string]bool{}
	names := map[string]int{}
	for _, vm := range inv.VMs {
		keys[vm.Key] = true
		names[vm.Name]++
		if len(vm.Disks) == 0 && !vm.Template {
			r.JoinQuality.VMsWithoutDisks++
		}
		if len(vm.NICs) == 0 && !vm.Template {
			r.JoinQuality.VMsWithoutNICs++
		}
	}
	for _, vm := range inv.VMs {
		rows := len(vm.Disks) + len(vm.NICs) + len(vm.Partitions)
		r.JoinQuality.ChildRows += rows
		if vm.VMID != "" || vm.UUID != "" {
			r.JoinQuality.JoinedByID += rows
		} else {
			r.JoinQuality.JoinedByName += rows
		}
	}
	sort.Strings(r.ParsedSheets)
	sort.Strings(r.MissingSheets)
	sort.Strings(r.UnsupportedSheets)
	if len(inv.VMs) == 0 {
		r.Errors = append(r.Errors, "vInfo contains no virtual machines")
	}
	return r
}
