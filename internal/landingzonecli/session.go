package landingzonecli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/landingzone"
)

// Generator is the capture capability consumed by the interactive workflow.
type Generator interface {
	Generate(context.Context, landingzone.Input) (landingzone.Result, error)
}

// Session owns input cancellation while collecting. Its clock and agent are injected.
// Input must close promptly and unblock Read when canceled (as os.Stdin and pipes do).
type Session struct {
	Input         io.ReadCloser
	Output        io.Writer
	Generator     Generator
	Actor         string
	Now           func() time.Time
	MaxInputBytes int
}

type dialogue struct {
	reader    *bufio.Reader
	output    io.Writer
	remaining int
}

func (d *dialogue) line(ctx context.Context, prompt string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if _, err := fmt.Fprint(d.output, prompt); err != nil {
		return "", ErrOutput
	}
	data, err := d.reader.ReadSlice('\n')
	d.remaining -= len(data)
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if errors.Is(err, bufio.ErrBufferFull) || d.remaining < 0 {
		return "", landingzone.ErrLimit
	}
	// EOF, even with a partial last line, is not an approval or a complete form field.
	if err != nil {
		return "", ErrInput
	}
	return strings.TrimSpace(string(data)), nil
}

// Capture confirms a selected saved design, then collects independent customer inputs.
// captured=false with no error means the operator declined approval.
// Human input has no execution deadline beyond the caller's cancellation context.
func (s Session) Capture(ctx context.Context, designPath string, maxDesignBytes int) (result landingzone.Result, captured bool, resultErr error) {
	if s.Input == nil || s.Output == nil || s.Generator == nil || s.Now == nil || s.Actor == "" || s.MaxInputBytes <= 0 {
		return result, false, ErrInput
	}
	ownedInput, release, err := pollableInput(s.Input)
	if err != nil {
		return result, false, err
	}
	defer release()
	s.Input = ownedInput
	stop := closeOnCancel(ctx, s.Input)
	defer stop()
	p, err := loadPreview(ctx, designPath, maxDesignBytes)
	if err != nil {
		return result, false, err
	}
	if _, err := fmt.Fprintf(s.Output, "Review the saved diagrams before approving:\nOption 1: %q\nOption 2: %q\nApproval is local design confirmation only; it authorizes no cloud operation.\n", p.diagrams["option1"], p.diagrams["option2"]); err != nil {
		return result, false, ErrOutput
	}
	d := dialogue{reader: bufio.NewReaderSize(lineInput{s.Input}, 256), output: s.Output, remaining: s.MaxInputBytes}
	var option string
	for {
		option, err = d.line(ctx, "Select design option (1 or 2): ")
		if err != nil {
			return result, false, err
		}
		if option == "1" || option == "2" {
			option = "option" + option
			break
		}
		if option == "option1" || option == "option2" {
			break
		}
		if _, err := fmt.Fprintln(s.Output, "Choose option 1 or option 2."); err != nil {
			return result, false, ErrOutput
		}
	}
	for {
		answer, err := d.line(ctx, "Approve this exact design option? Type yes or no: ")
		if err != nil {
			return result, false, err
		}
		if strings.EqualFold(answer, "no") {
			return result, false, nil
		}
		if strings.EqualFold(answer, "yes") {
			break
		}
		if _, err := fmt.Fprintln(s.Output, "Explicit yes or no is required."); err != nil {
			return result, false, ErrOutput
		}
	}
	if err := p.unchanged(ctx, maxDesignBytes); err != nil {
		return result, false, err
	}
	input := landingzone.Input{Design: p.refs[option], Approval: landingzone.Approval{Approved: true, Actor: s.Actor, ApprovedAt: s.Now().UTC()}}
	if _, err := fmt.Fprintln(s.Output, "Landing-zone inputs are independent of the design. Synchronization is not checked; Terraform will not run."); err != nil {
		return result, false, ErrOutput
	}
	fields := []string{"target_type", "region", "zone", "vpc_name", "subnet_name", "security_group_name", "public_ip"}
	for _, field := range fields {
		if err := d.field(ctx, field, &input.Request); err != nil {
			return result, false, err
		}
	}
	for {
		if err := landingzone.ValidateRequest(input.Request); err != nil {
			var field *landingzone.FieldError
			if !errors.As(err, &field) {
				return result, false, ErrInput
			}
			if _, err := fmt.Fprintln(s.Output, "Invalid field; enter a supported type, lowercase resource name, or matching region/zone."); err != nil {
				return result, false, ErrOutput
			}
			if err := d.field(ctx, field.Field, &input.Request); err != nil {
				return result, false, err
			}
			continue
		}
		break
	}
	if err := p.unchanged(ctx, maxDesignBytes); err != nil {
		return result, false, err
	}
	result, err = s.Generator.Generate(ctx, input)
	if err != nil {
		return landingzone.Result{}, false, err
	}
	if err := ctx.Err(); err != nil {
		return landingzone.Result{}, false, err
	}
	if landingzone.ValidateResult(result) != nil || result.Request != input.Request || result.Design != input.Design || result.Approval != input.Approval {
		return landingzone.Result{}, false, ErrInput
	}
	public := "NO"
	if result.Request.PublicIP {
		public = "YES"
	}
	if _, err := fmt.Fprintf(s.Output, "Captured request:\nTarget Type: %s\nRegion: %s\nZone: %s\nVPC: %s\nSubnet: %s\nSecurity Group: %s\nPublic IP: %s\n", result.Request.TargetType, result.Request.Region, result.Request.Zone, result.Request.VPCName, result.Request.SubnetName, result.Request.SecurityGroupName, public); err != nil {
		return landingzone.Result{}, false, ErrOutput
	}
	return result, true, nil
}

func (d *dialogue) field(ctx context.Context, field string, r *landingzone.Request) error {
	prompts := map[string]string{"target_type": "Target Type [Autoprovision]: ", "region": "Region: ", "zone": "Zone: ", "vpc_name": "VPC name: ", "subnet_name": "Subnet name: ", "security_group_name": "Security Group name: ", "public_ip": "Public IP [NO] (YES/NO): "}
	prompt, ok := prompts[field]
	if !ok {
		return ErrInput
	}
	for {
		value, err := d.line(ctx, prompt)
		if err != nil {
			return err
		}
		switch field {
		case "target_type":
			if value == "" || strings.EqualFold(value, "Autoprovision") {
				value = "Autoprovision"
			}
			r.TargetType = value
		case "region":
			r.Region = value
		case "zone":
			r.Zone = value
		case "vpc_name":
			r.VPCName = value
		case "subnet_name":
			r.SubnetName = value
		case "security_group_name":
			r.SecurityGroupName = value
		case "public_ip":
			if value == "" || strings.EqualFold(value, "NO") {
				r.PublicIP = false
			} else if strings.EqualFold(value, "YES") {
				r.PublicIP = true
			} else {
				if _, err := fmt.Fprintln(d.output, "Public IP must be YES or NO."); err != nil {
					return ErrOutput
				}
				continue
			}
		}
		return nil
	}
}

func closeOnCancel(ctx context.Context, input io.Closer) func() {
	done, exited := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(exited)
		select {
		case <-ctx.Done():
			_ = input.Close()
		case <-done:
		}
	}()
	return func() { close(done); <-exited }
}
