package storetest

import "testing"

// isUUID accepts the lower-case, hyphenated form alone: anything else is not
// an id the store hands out.
func TestIsUUID(t *testing.T) {
	for _, s := range []string{
		"00000000-0000-0000-0000-000000000000",
		"3f2a9c1e-7b4d-4e8a-9c21-5d6f7a8b9c0d",
	} {
		if !isUUID(s) {
			t.Errorf("isUUID(%q) is false", s)
		}
	}
	for _, s := range []string{
		"3F2A9C1E-7B4D-4E8A-9C21-5D6F7A8B9C0D", // upper case
		"3f2a9c1e7b4d4e8a9c215d6f7a8b9c0d",     // no hyphens
		"3f2a9c1e-7b4d-4e8a-9c21-5d6f7a8b9c0",  // a character short
		"3f2a9c1e-7b4d-4e8a-9c21-5d6f7a8b9c0g", // not hex
		"",
	} {
		if isUUID(s) {
			t.Errorf("isUUID(%q) is true", s)
		}
	}
}
