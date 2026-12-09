package orchestrator

import "strings"

const (
	roleProjectOperator = "PROJECT_OPERATOR"
	roleApprover        = "APPROVER"
	roleEngineer        = "ENGINEER"
	roleTenantAdmin     = "TENANT_ADMIN"
	roleAuditor         = "AUDITOR"
	rolePlatformAdmin   = "PLATFORM_ADMIN"
)

var knownRoles = map[string]struct{}{
	roleProjectOperator: {},
	roleApprover:        {},
	roleEngineer:        {},
	roleTenantAdmin:     {},
	roleAuditor:         {},
	rolePlatformAdmin:   {},
}

func normalizeRoles(roles []string) ([]string, error) {
	if len(roles) == 0 {
		return nil, errForbidden("role is required")
	}
	seen := map[string]struct{}{}
	out := make([]string, 0, len(roles))
	for _, role := range roles {
		role = strings.ToUpper(strings.TrimSpace(role))
		if _, ok := knownRoles[role]; !ok {
			return nil, errForbidden("role is not recognized")
		}
		if _, ok := seen[role]; ok {
			continue
		}
		seen[role] = struct{}{}
		out = append(out, role)
	}
	return out, nil
}

func hasRole(actor Actor, want ...string) bool {
	have := map[string]struct{}{}
	for _, role := range actor.Roles {
		have[role] = struct{}{}
	}
	for _, role := range want {
		if _, ok := have[role]; ok {
			return true
		}
	}
	return false
}

func requireRead(actor Actor) error {
	if hasRole(actor, roleProjectOperator, roleApprover, roleEngineer, roleTenantAdmin, roleAuditor, rolePlatformAdmin) {
		return nil
	}
	return errForbidden("read access is not allowed for this role")
}

func requireOperate(actor Actor) error {
	if hasRole(actor, roleProjectOperator) {
		return nil
	}
	return errForbidden("project operator role is required")
}

func requireApprove(actor Actor) error {
	if hasRole(actor, roleApprover) {
		return nil
	}
	return errForbidden("approver role is required")
}

func requireEngineer(actor Actor) error {
	if hasRole(actor, roleEngineer) {
		return nil
	}
	return errForbidden("engineer role is required")
}

func hidesRestrictedPayload(actor Actor) bool {
	return hasRole(actor, roleTenantAdmin, roleAuditor) && !hasRole(actor, roleProjectOperator, roleApprover, roleEngineer)
}
