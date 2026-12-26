package v1

// UserRegistered is emitted when a new user registers in the system.
type UserRegistered struct {
	Email string `json:"email"`
	Name  string `json:"name"`
}
