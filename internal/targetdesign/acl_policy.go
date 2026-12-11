package targetdesign

import "fmt"

// AuthorACLPolicyArgs is the tool input for targetdesign.author_acl_policy.
type AuthorACLPolicyArgs struct {
	Policy SecurityGroupPolicy
}

// AuthorACLPolicy builds subnet ACL rules for SG_AND_ACL options from the shared SG policy.
// ACL rules are stateless: each allow gets a return-traffic rule, then a default deny.
func AuthorACLPolicy(args AuthorACLPolicyArgs) []ACLRule {
	out := make([]ACLRule, 0, len(args.Policy.Rules)*2+2)
	n := 0
	nextID := func() string {
		n++
		return fmt.Sprintf("acl-%d", n)
	}
	for _, r := range args.Policy.Rules {
		ports := Ports{Min: r.PortMin, Max: r.PortMax}
		if ports.Max == 0 {
			ports.Max = ports.Min
		}
		out = append(out, ACLRule{
			ID: nextID(), Action: "allow", Direction: r.Direction, Protocol: r.Protocol,
			Source: r.Source, Destination: r.Destination,
			DestinationPorts: ports, Origin: r.Origin, SourceRuleRefs: append([]string(nil), r.SourceRuleRefs...),
		})
		retDir := "egress"
		if r.Direction == "egress" {
			retDir = "ingress"
		}
		out = append(out, ACLRule{
			ID: nextID(), Action: "allow", Direction: retDir, Protocol: r.Protocol,
			Source: r.Destination, Destination: r.Source,
			SourcePorts: ports, Origin: r.Origin, SourceRuleRefs: append([]string(nil), r.SourceRuleRefs...),
		})
	}
	out = append(out,
		ACLRule{ID: nextID(), Action: "deny", Direction: "ingress", Protocol: "all", Source: "0.0.0.0/0", Destination: "0.0.0.0/0"},
		ACLRule{ID: nextID(), Action: "deny", Direction: "egress", Protocol: "all", Source: "0.0.0.0/0", Destination: "0.0.0.0/0"},
	)
	return out
}
