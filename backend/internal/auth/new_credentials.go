package auth

import "errors"

// ValidateNewPassword follows the setup API byte limits. Existing credentials
// are still verified by the login path without applying the creation policy.
func ValidateNewPassword(value string) error {
	if len(value) < 6 || len(value) > 72 {
		return errors.New("password must be between 6 and 72 bytes")
	}
	return nil
}
