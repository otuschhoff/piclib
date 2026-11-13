package runtimehost

type RemotePolicyDTO struct {
	MaxAgeSeconds string `json:"maxAgeSeconds"`
	Revision      string `json:"revision"`
}
type AccessTokenDTO struct {
	ID          string `json:"id"`
	PrincipalID string `json:"principalId"`
	Username    string `json:"username"`
	Role        string `json:"role"`
	Scope       string `json:"scope"`
	Label       string `json:"label"`
	CreatedAt   string `json:"createdAt"`
	ExpiresAt   string `json:"expiresAt"`
	Revision    string `json:"revision"`
	Revoked     bool   `json:"revoked"`
}
type DeviceDTO struct {
	ID          string `json:"id"`
	PrincipalID string `json:"principalId"`
	Username    string `json:"username"`
	Role        string `json:"role"`
	Label       string `json:"label"`
	Origin      string `json:"origin"`
	TokenID     string `json:"tokenId"`
	CreatedAt   string `json:"createdAt"`
	ExpiresAt   string `json:"expiresAt"`
	LastSeen    string `json:"lastSeen"`
}
type AccessSettingsDTO struct {
	Policy  RemotePolicyDTO  `json:"policy"`
	Tokens  []AccessTokenDTO `json:"tokens"`
	Devices []DeviceDTO      `json:"devices"`
}
type TokenIssueCommand struct {
	PrincipalID     string `json:"principalId"`
	Role            string `json:"role"`
	Scope           string `json:"scope"`
	Label           string `json:"label"`
	LifetimeSeconds string `json:"lifetimeSeconds"`
}
type TokenRotateCommand struct {
	ID               string `json:"id"`
	ExpectedRevision string `json:"expectedRevision"`
}
type AccessRevokeCommand struct {
	ID string `json:"id"`
}
type TokenIssuedDTO struct {
	Token      string         `json:"token"`
	Credential AccessTokenDTO `json:"credential"`
}
type RemotePolicyCommand struct {
	ExpectedRevision string `json:"expectedRevision"`
	MaxAgeSeconds    string `json:"maxAgeSeconds"`
}
type TokenExchangeCommand struct {
	Token string `json:"token"`
	Label string `json:"label"`
}
type ConnectionStartCommand struct {
	Label string `json:"label"`
}
type ConnectionCommand struct {
	ID string `json:"id"`
}
type ConnectionAnswerCommand struct {
	ID     string `json:"id"`
	Number string `json:"number"`
}
type ConnectionDecisionCommand struct {
	ID          string `json:"id"`
	Approve     bool   `json:"approve"`
	PrincipalID string `json:"principalId"`
	Role        string `json:"role"`
}
type ConnectionDTO struct {
	ID        string   `json:"id"`
	Choices   []string `json:"choices"`
	ExpiresAt string   `json:"expiresAt"`
	Status    string   `json:"status"`
}
type DesktopConnectionDTO struct {
	ID            string `json:"id"`
	Label         string `json:"label"`
	Origin        string `json:"origin"`
	CorrectNumber string `json:"correctNumber"`
	ExpiresAt     string `json:"expiresAt"`
	Answered      bool   `json:"answered"`
	Status        string `json:"status"`
}
type DesktopConnectionsDTO struct {
	Requests []DesktopConnectionDTO `json:"requests"`
}
