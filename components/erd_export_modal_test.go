package components

import "testing"

func TestSafeERDFilenameProvidesFallbackForFilteredNames(t *testing.T) {
	if got := safeERDFilename("数据库/??"); got != "erd" {
		t.Fatalf("safeERDFilename() = %q, want fallback %q", got, "erd")
	}
	if got := safeERDFilename("public.users"); got != "public_users" {
		t.Fatalf("safeERDFilename() = %q, want %q", got, "public_users")
	}
}
