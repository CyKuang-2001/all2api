package codearts

import (
	"errors"
	"testing"
)

func TestDesktopSessionUnsupported(t *testing.T) {
	_, err := ReadDesktopSession("")
	if !errors.Is(err, ErrUnsupportedPlatform) {
		t.Fatalf("err=%v want ErrUnsupportedPlatform", err)
	}
}
