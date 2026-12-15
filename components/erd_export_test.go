package components

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestWriteERDFileExistingAndCancellation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "diagram.mmd")
	if err := writeERDFile(context.Background(), path, []byte("first"), false); err != nil {
		t.Fatal(err)
	}
	if err := writeERDFile(context.Background(), path, []byte("second"), false); !errors.Is(err, os.ErrExist) {
		t.Fatalf("expected existing-file error, got %v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != "first" {
		t.Fatalf("existing file changed: %q, %v", got, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := writeERDFile(ctx, path, []byte("canceled"), true); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation, got %v", err)
	}
	if err := writeERDFile(context.Background(), path, []byte("confirmed"), true); err != nil {
		t.Fatal(err)
	}
	got, err = os.ReadFile(path)
	if err != nil || string(got) != "confirmed" {
		t.Fatalf("confirmed overwrite failed: %q, %v", got, err)
	}
}

func TestERDDefaultFileNameStaysInExportDirectory(t *testing.T) {
	if got := erdDefaultFileName("../shop/a"); got != "lazysql____shop_a.mmd" {
		t.Fatalf("unsafe default name: %q", got)
	}
}
