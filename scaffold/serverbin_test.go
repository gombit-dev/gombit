package scaffold

import (
	"runtime"
	"testing"
)

func TestServerBinName(t *testing.T) {
	got := serverBinName()
	if runtime.GOOS == "windows" {
		if got != "server.exe" {
			t.Fatalf("serverBinName() = %q, want server.exe", got)
		}
		return
	}
	if got != "server" {
		t.Fatalf("serverBinName() = %q, want server", got)
	}
}
