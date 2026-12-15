package reporting

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
)

// RenderPDF builds a minimal text PDF from the same snapshot used for JSON.
func RenderPDF(snap Snapshot) ([]byte, string, error) {
	lines := []string{
		"MaaS Phase 1 Project Report",
		fmt.Sprintf("Schema: %s", SchemaVersion),
		fmt.Sprintf("Generated: %s", snap.GeneratedAt.UTC().Format("2006-01-02 15:04:05 UTC")),
		fmt.Sprintf("Project: %s (%s)", snap.ProjectName, snap.ProjectID),
		fmt.Sprintf("Tenant: %s", snap.TenantID),
		fmt.Sprintf("Status: %s  Mode: %s  Version: %d", snap.ProjectStatus, snap.ExecutionMode, snap.ProjectVersion),
		"",
		"VMs:",
	}
	for _, vm := range snap.VMs {
		lines = append(lines, fmt.Sprintf("  - %s target=%s rsync=%s/%s ready=%s cutover=%v",
			vm.SourceVMID, vm.TargetVSIID, vm.RsyncStage, vm.RsyncStatus, vm.Readiness, vm.RsyncCutoverConfirmed))
	}
	lines = append(lines, "", "Stages:")
	for _, st := range snap.Stages {
		lines = append(lines, fmt.Sprintf("  - %s: %s", st.Stage, st.State))
	}
	lines = append(lines, "", fmt.Sprintf("Approvals: %d  Executions: %d  Artifacts: %d  Handoffs: %d",
		len(snap.Approvals), len(snap.Executions), len(snap.Artifacts), snap.HandoffCount))
	if snap.TerraformPlan != nil {
		lines = append(lines, fmt.Sprintf("Terraform plan: %s sha=%s", snap.TerraformPlan.ID, short(snap.TerraformPlan.SHA256)))
	}
	if snap.TerraformApply != nil {
		lines = append(lines, fmt.Sprintf("Terraform apply: %s sha=%s", snap.TerraformApply.ID, short(snap.TerraformApply.SHA256)))
	}
	lines = append(lines, "", "Readiness reports:")
	for _, id := range snap.ReadinessRefs {
		lines = append(lines, "  - "+id)
	}
	lines = append(lines, "", "Cutover outcomes:")
	for _, id := range snap.CutoverRefs {
		lines = append(lines, "  - "+id)
	}
	raw, err := buildSimplePDF(lines)
	if err != nil {
		return nil, "", err
	}
	if ContainsSecret(raw) {
		return nil, "", fmt.Errorf("pdf contains secret material")
	}
	sum := sha256.Sum256(raw)
	return raw, hex.EncodeToString(sum[:]), nil
}

func short(s string) string {
	if len(s) > 12 {
		return s[:12]
	}
	return s
}

func buildSimplePDF(lines []string) ([]byte, error) {
	escaped := make([]string, 0, len(lines))
	for _, line := range lines {
		escaped = append(escaped, pdfEscape(line))
	}
	// Single page, Helvetica 10pt, top-down text.
	var content bytes.Buffer
	content.WriteString("BT /F1 10 Tf 50 780 Td 14 TL\n")
	for i, line := range escaped {
		if i == 0 {
			fmt.Fprintf(&content, "(%s) Tj\n", line)
		} else {
			fmt.Fprintf(&content, "T* (%s) Tj\n", line)
		}
	}
	content.WriteString("ET\n")
	stream := content.Bytes()

	var buf bytes.Buffer
	write := func(s string) { buf.WriteString(s) }
	offsets := make([]int, 0, 8)
	write("%PDF-1.4\n")
	obj := func(body string) {
		offsets = append(offsets, buf.Len())
		fmt.Fprintf(&buf, "%d 0 obj\n%s\nendobj\n", len(offsets), body)
	}
	obj("<< /Type /Catalog /Pages 2 0 R >>")
	obj("<< /Type /Pages /Kids [3 0 R] /Count 1 >>")
	obj("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>")
	obj(fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(stream), stream))
	obj("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>")
	xref := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 %d\n", len(offsets)+1)
	write("0000000000 65535 f \n")
	for _, off := range offsets {
		fmt.Fprintf(&buf, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&buf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets)+1, xref)
	return buf.Bytes(), nil
}

func pdfEscape(s string) string {
	s = strings.ReplaceAll(s, "\\", "\\\\")
	s = strings.ReplaceAll(s, "(", "\\(")
	s = strings.ReplaceAll(s, ")", "\\)")
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	if len(s) > 110 {
		s = s[:107] + "..."
	}
	return s
}
