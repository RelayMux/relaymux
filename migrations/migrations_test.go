package migrations

import "testing"

func TestForDialect(t *testing.T) {
	for _, dialect := range []string{"sqlite", "postgres"} {
		files, err := ForDialect(dialect)
		if err != nil {
			t.Fatalf("ForDialect(%q) error = %v", dialect, err)
		}
		if len(files) == 0 {
			t.Fatalf("ForDialect(%q) returned 0 migrations", dialect)
		}
	}
	if _, err := ForDialect("mysql"); err == nil {
		t.Fatal("expected error for unsupported dialect")
	}
}
