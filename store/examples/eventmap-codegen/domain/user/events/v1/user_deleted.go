package v1

// UserDeleted is emitted when a user account is deleted.
type UserDeleted struct {
	Reason string `json:"reason"`
}
