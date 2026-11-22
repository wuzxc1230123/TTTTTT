package models

// AuthFlow is a short-lived state of a login or a verification: the password
// confirmation of a sensitive action (proof, P1), and from P2 on the second
// factor's pending logins and setups. TokenHash is the SHA-256 of the token
// handed out; nothing stores the token itself. Kind says what the flow is,
// Purpose (for a proof) which action it vouches for, Data whatever the kind
// keeps (for a proof: nil). ExpiresAt is Unix seconds.
type AuthFlow struct {
	TokenHash string `gorm:"primaryKey;size:64"`
	Kind      string `gorm:"size:32"` // proof; P2: login, totp_setup, passkey_setup, ...
	AccountID int    ``               // sys_user.id
	Purpose   string `gorm:"size:64"`
	Data      []byte
	ExpiresAt int64 `` // Unix seconds
	CreatedAt int64 `` // Unix seconds
}

func (*AuthFlow) TableName() string { return "nasub_auth_flow" }
