// Package newapi is the type layer of the new-api integration: the channel
// and pool shapes the management API client shares with the business, and
// the masking of what text from new-api may quote of secrets.
package newapi

// MaskJSON hides the keys quoted in the strings of a JSON text, as text from
// a pool leaves this package.
func MaskJSON(s string) string { return maskJSON(s, MaskKeys) }
