package targetdesign

import (
	"context"
	"slices"
	"strconv"
)

func plannedID(key string) string         { return "planned-" + digest([]byte(key))[:16] }
func subnetACLID(req Requirements) string { return plannedID("acl:" + req.Name + ":" + req.SubnetCIDR) }

func buildBothOptions(ctx context.Context, work *designWork) (*designWork, error) {
	for number := 1; number <= 2; number++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		work.result.Options = append(work.result.Options, buildOption(work, number))
	}
	return work, nil
}

func buildOption(work *designWork, number int) DesignSpec {
	req := work.result.Requirements
	option := DesignSpec{ID: "option" + strconv.Itoa(number), Name: req.Name, Placement: req.Placement, AddressPrefix: req.AddressPrefix, SubnetCIDR: req.SubnetCIDR, PublicGateway: number == 1, NetworkACL: subnetACLID(req), SecurityPolicyStatus: "deferred"}
	for _, r := range work.selected {
		key := r.Kind + ":" + r.ID
		id := plannedID(key)
		profile := work.mappings[key].Recommendation
		public := number == 2 && slices.Contains(req.PublicWorkloads, key)
		option.Workloads = append(option.Workloads, Workload{SourceKey: key, ID: id, NIC: id + "-nic", SecurityGroup: id + "-sg", Profile: profile.Profile, VCPUs: profile.VCPUs, RAMGB: profile.RAMGB, FloatingIP: public})
		if number == 2 && !public {
			option.PublicGateway = true
		}
	}
	return option
}
