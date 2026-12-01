package landingzonecli

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	terraformclient "github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/terraform"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/landingzone"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/landingzoneprovision"
)

// Provision runs the explicit execution mode. Credentials never enter the capture graph.
// It saves a plan first, and applies only after the exact displayed approval phrase.
func Provision(ctx context.Context, input io.ReadCloser, out io.Writer, record landingzone.Result, parent, module string, timeout time.Duration) error {
	if input == nil || out == nil || timeout <= 0 {
		return ErrInput
	}
	key := os.Getenv("IBM_API_KEY")
	if key == "" {
		return fmt.Errorf("set IBM_API_KEY in the process environment before provisioning")
	}
	client, err := terraformclient.NewClient(terraformclient.Config{APIKey: key, Timeout: timeout, MaxResponseBytes: 64 << 20})
	if err != nil {
		return err
	}
	defer func() { _ = client.Close() }()
	reader, release, err := pollableInput(input)
	if err != nil {
		return err
	}
	defer release()
	stop := closeOnCancel(ctx, reader)
	defer stop()
	d := dialogue{reader: bufio.NewReaderSize(lineInput{reader}, 256), output: out, remaining: 64 << 10}
	var p landingzoneprovision.Parameters
	if p.ResourceGroup, err = d.line(ctx, "Existing resource group [Default]: "); err != nil {
		return err
	}
	if p.ResourceGroup == "" {
		p.ResourceGroup = "Default"
	}
	if p.NetworkCIDR, err = d.line(ctx, "VPC IPv4 address-prefix CIDR: "); err != nil {
		return err
	}
	if p.SubnetCIDR, err = d.line(ctx, "Subnet IPv4 CIDR: "); err != nil {
		return err
	}
	if landingzoneprovision.ValidateParameters(record.Request, p) != nil {
		return landingzoneprovision.ErrInput
	}
	if _, err := fmt.Fprintln(out, "Authenticating an isolated IBM CLI session, then running Terraform init, validate and plan. No apply yet."); err != nil {
		return ErrOutput
	}
	dir := filepath.Join(parent, "terraform")
	plan, err := landingzoneprovision.Prepare(ctx, client, record, p, module, dir)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(out, "Saved Terraform plan\nAccount: %s\nRegion: %s\nZone: %s\nResource group: %s\nVPC: %s\nSubnet: %s (%s)\nSecurity group: %s\nSecurity: closed; no public IP, public gateway, Transit Gateway or compute\n", plan.AccountID, plan.Request.Region, plan.Request.Zone, p.ResourceGroup, plan.Request.VPCName, plan.Request.SubnetName, p.SubnetCIDR, plan.Request.SecurityGroupName); err != nil {
		return ErrOutput
	}
	for _, change := range plan.Changes {
		if _, err := fmt.Fprintf(out, "Create: %s\n", change.Address); err != nil {
			return ErrOutput
		}
	}
	phrase := "apply " + plan.Digest
	if _, err := fmt.Fprintf(out, "Plan SHA256: %s\nNo design synchronization or source-range overlap verification was performed. Review execution-plan.json and the network ranges before creation.\n", plan.Digest); err != nil {
		return ErrOutput
	}
	answer, err := d.line(ctx, "To create these resources, type '"+phrase+"' (anything else keeps the plan only): ")
	if err != nil {
		return err
	}
	if answer != phrase {
		_, err := fmt.Fprintln(out, "Plan saved; creation not approved. Terraform apply was not run.")
		return err
	}
	if err := landingzoneprovision.Apply(ctx, client, plan, answer, fmt.Sprintf("os-uid:%d", os.Geteuid())); err != nil {
		return err
	}
	_, err = fmt.Fprintln(out, "Landing zone applied. Private state and cloud outputs are saved in the terraform directory. No compute or migration was started.")
	return err
}
