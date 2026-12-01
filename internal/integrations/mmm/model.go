package mmm

// RegisterInput contains the fields sent to clouduser add. The provider is IBM.
type RegisterInput struct {
	Name   string
	Region string
	APIKey string `json:"-"`
}

// Observation contains only the selected remote user's identity and readiness.
type Observation struct {
	Found                         bool
	Name, Region, Provider, State string
}
