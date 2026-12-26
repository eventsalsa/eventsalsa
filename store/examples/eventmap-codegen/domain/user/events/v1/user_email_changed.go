package v1

// UserEmailChanged is emitted when a user changes their email address.
type UserEmailChanged struct {
	OldEmail string `json:"old_email"`
	NewEmail string `json:"new_email"`
}
