package orchestrator

import "testing"

func TestMintAndParseLocalToken(t *testing.T) {
	orch := &Orchestrator{}
	orch.SetJWTSecret("unit-secret")
	tok, err := orch.MintLocalToken(TokenRequest{
		TenantID: "11111111-1111-1111-1111-111111111111",
		ActorID:  "op",
		Roles:    []string{"PROJECT_OPERATOR", "APPROVER"},
	})
	if err != nil {
		t.Fatal(err)
	}
	actor, err := orch.ParseBearer("Bearer " + tok.Token)
	if err != nil {
		t.Fatal(err)
	}
	if actor.TenantID != tok.TenantID || actor.UserID != "op" {
		t.Fatalf("actor = %+v", actor)
	}
	if !hasRole(actor, roleProjectOperator) || !hasRole(actor, roleApprover) {
		t.Fatalf("roles = %v", actor.Roles)
	}
}

func TestParseBearerRejectsMissingAndInvalidToken(t *testing.T) {
	orch := &Orchestrator{}
	orch.SetJWTSecret("unit-secret")
	if _, err := orch.ParseBearer(""); err == nil {
		t.Fatal("expected missing token to fail")
	}
	if _, err := orch.ParseBearer("Bearer not-a-jwt"); err == nil {
		t.Fatal("expected invalid token to fail")
	}
}
