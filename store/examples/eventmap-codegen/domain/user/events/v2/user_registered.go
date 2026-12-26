package v2

// UserRegistered is version 2 with country and registration timestamp fields.
type UserRegistered struct {
	Email        string `json:"email"`
	Name         string `json:"name"`
	Country      string `json:"country"`
	RegisteredAt int64  `json:"registered_at"`
}
